package server

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const storePackageLimit = 16 << 30
const storeTransferTimeout = 2 * time.Hour

var storeContentID = regexp.MustCompile(`^[A-Z]{2}[0-9]{4}-[A-Z]{4}[0-9]{5}_[0-9]{2}-[A-Z0-9_]{16}$`)

const storeAdminAuthorization = `WITH administrator AS MATERIALIZED (
	SELECT id FROM users WHERE id=$1 AND administrator AND status='active' FOR UPDATE
), authorized AS MATERIALIZED (
	SELECT s.user_id FROM sessions s JOIN administrator a ON a.id=s.user_id
	WHERE s.token_hash=$2 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp()
	FOR UPDATE OF s
) `

func (s *server) adminUploadStorePackage(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	dir := s.cfg.StorePackageDir
	if dir == "" {
		writeError(w, http.StatusServiceUnavailable, "package storage is not configured")
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		writeError(w, http.StatusUnsupportedMediaType, "upload the PKG as application/octet-stream")
		return
	}
	if r.ContentLength > storePackageLimit {
		writeError(w, http.StatusRequestEntityTooLarge, "package exceeds 16 GiB")
		return
	}
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	description := strings.TrimSpace(r.URL.Query().Get("description"))
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	if title == "" || category == "" || len(title) > 160 || len(description) > 2000 || len(category) > 80 ||
		!utf8.ValidString(title+description+category) || strings.ContainsRune(title+description+category, 0) {
		writeError(w, http.StatusBadRequest, "invalid title, description or category")
		return
	}
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(storeTransferTimeout)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	defer controller.SetReadDeadline(time.Time{})
	r.Body = http.MaxBytesReader(w, r.Body, storePackageLimit)
	var header [128]byte
	if _, err := io.ReadFull(r.Body, header[:]); err != nil {
		writeError(w, http.StatusBadRequest, "incomplete PS3 PKG header")
		return
	}
	contentID, size, ok := storePackageHeader(header[:])
	if !ok || (r.ContentLength >= 0 && uint64(r.ContentLength) != size) {
		writeError(w, http.StatusBadRequest, "invalid retail PS3 PKG header or size")
		return
	}
	file, err := os.CreateTemp(dir, "package-*")
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "package storage unavailable")
		return
	}
	keep := false
	defer func() {
		_ = file.Close()
		if !keep {
			_ = os.Remove(file.Name())
		}
	}()
	hash := sha256.New()
	output := io.MultiWriter(file, hash)
	if _, err := output.Write(header[:]); err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not save package")
		return
	}
	remaining := int64(size) - int64(len(header))
	written, err := io.Copy(output, io.LimitReader(r.Body, remaining))
	_, tailErr := io.ReadFull(r.Body, make([]byte, 1))
	if err != nil || written != remaining || tailErr != io.EOF {
		writeError(w, http.StatusBadRequest, "package upload does not match declared size")
		return
	}
	if err := file.Sync(); err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not sync package")
		return
	}
	if err := file.Close(); err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not close package")
		return
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	keep = true // A lost DB reply may follow a committed insert.
	err = s.db.QueryRow(r.Context(), storeAdminAuthorization+`, saved AS (
		INSERT INTO store_packages(content_id,title,description,category,file_name,byte_size,sha256,updated_by)
		SELECT $3,$4,$5,$6,$7,$8,$9,user_id FROM authorized ON CONFLICT (content_id) DO NOTHING RETURNING content_id
	), audited AS (
		INSERT INTO admin_audit(actor_id,action,reason) SELECT $1,'store.upload',content_id FROM saved
	) SELECT content_id FROM saved`, actor, auth.TokenHash(bearer(r)), contentID, title, description,
		category, filepath.Base(file.Name()), int64(size), digest).Scan(&contentID)
	if errors.Is(err, pgx.ErrNoRows) {
		keep = false
		writeError(w, http.StatusConflict, "content ID already exists or admin session expired")
		return
	}
	if err != nil {
		var sqlErr *pgconn.PgError
		keep = !errors.As(err, &sqlErr)
		writeError(w, http.StatusServiceUnavailable, "could not register package")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"content_id": contentID, "sha256": digest})
}

func storePackageHeader(header []byte) (string, uint64, bool) {
	if len(header) < 128 || string(header[:4]) != "\x7fPKG" || binary.BigEndian.Uint16(header[4:6]) != 0x8000 || binary.BigEndian.Uint16(header[6:8]) != 1 {
		return "", 0, false
	}
	size := binary.BigEndian.Uint64(header[24:32])
	offset := binary.BigEndian.Uint64(header[32:40])
	dataSize := binary.BigEndian.Uint64(header[40:48])
	id := strings.TrimRight(string(header[48:96]), "\x00")
	return id, size, size <= storePackageLimit && offset >= 128 && offset <= size && dataSize > 0 && dataSize <= size-offset && storeContentID.MatchString(id)
}

func (s *server) adminPublishStorePackage(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	var input struct {
		Published *bool `json:"published"`
	}
	id := r.PathValue("id")
	if !storeContentID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.Published == nil {
		writeError(w, http.StatusBadRequest, "published is required")
		return
	}
	if *input.Published && s.cfg.StorePackageDir == "" {
		writeError(w, http.StatusServiceUnavailable, "package storage is not configured")
		return
	}
	err := s.db.QueryRow(r.Context(), storeAdminAuthorization+`, saved AS (
		UPDATE store_packages SET published_at=CASE WHEN $4 THEN COALESCE(published_at,now()) END,
		updated_at=now(),updated_by=user_id FROM authorized WHERE content_id=$3 RETURNING content_id
	), audited AS (
		INSERT INTO admin_audit(actor_id,action,reason)
		SELECT $1,CASE WHEN $4 THEN 'store.publish' ELSE 'store.unpublish' END,content_id FROM saved
	) SELECT content_id FROM saved`, actor, auth.TokenHash(bearer(r)), id, *input.Published).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not change publication state")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) storeCatalog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.StorePackageDir == "" {
		writeError(w, http.StatusServiceUnavailable, "package storage is not configured")
		return
	}
	q, category := r.URL.Query().Get("q"), r.URL.Query().Get("category")
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if r.URL.Query().Get("page") == "" {
		page, err = 0, nil
	}
	if err != nil || page < 0 || page > 10000 || len(q) > 160 || len(category) > 80 || !utf8.ValidString(q+category) || strings.ContainsRune(q+category, 0) {
		writeError(w, http.StatusBadRequest, "invalid catalog filters")
		return
	}
	var items []byte
	err = s.db.QueryRow(r.Context(), `SELECT COALESCE(json_agg(item),'[]'::json) FROM (
		SELECT content_id,title,description,category,byte_size,sha256,'/v1/store/packages/'||content_id AS download_path
		FROM store_packages WHERE published_at IS NOT NULL AND ($1='' OR strpos(lower(title),lower($1))>0)
		AND ($2='' OR category=$2) ORDER BY content_id LIMIT 50 OFFSET $3) item`, q, category, page*50).Scan(&items)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "catalog unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(items)
}

func (s *server) storePackageDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	if s.cfg.StorePackageDir == "" || !storeContentID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	var name string
	var size int64
	err := s.db.QueryRow(r.Context(), `SELECT file_name,byte_size FROM store_packages WHERE content_id=$1 AND published_at IS NOT NULL`, id).Scan(&name, &size)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil || filepath.Base(name) != name || !strings.HasPrefix(name, "package-") {
		writeError(w, http.StatusServiceUnavailable, "package unavailable")
		return
	}
	file, err := os.Open(filepath.Join(s.cfg.StorePackageDir, name))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "package unavailable")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		writeError(w, http.StatusServiceUnavailable, "package unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+`.pkg"`)
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(storeTransferTimeout))
	http.ServeContent(w, r, id+".pkg", time.Time{}, file)
}
