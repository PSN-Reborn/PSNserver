package server

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

const newsImageLimit = 700 << 10
const newsFormLimit = newsImageLimit + (32 << 10)

var newsPage = template.Must(template.New("news").Parse(`<!doctype html>
<meta charset="utf-8"><title>{{.Title}}</title>
<h1>{{.Title}}</h1><pre style="white-space:pre-wrap;font:inherit">{{.Body}}</pre>`))

func (s *server) whatsNewTiles(ctx context.Context) ([]compat.WhatsNewTile, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT id::text,title,published_at,updated_at FROM whats_new_news
		WHERE published_at IS NOT NULL ORDER BY published_at DESC,id DESC LIMIT 8`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[compat.WhatsNewTile])
}

func (s *server) serveNews(w http.ResponseWriter, r *http.Request) {
	var item struct{ Title, Body string }
	if !s.readPublishedNews(w, r, `SELECT title,body FROM whats_new_news WHERE id=$1 AND published_at IS NOT NULL`, &item.Title, &item.Body) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method != http.MethodHead {
		_ = newsPage.Execute(w, item)
	}
}

func (s *server) serveNewsImage(w http.ResponseWriter, r *http.Request) {
	var image []byte
	if !s.readPublishedNews(w, r, `SELECT image_png FROM whats_new_news WHERE id=$1 AND published_at IS NOT NULL`, &image) {
		return
	}
	w.Header().Set("Content-Type", "image/png")
	http.ServeContent(w, r, "news.png", time.Time{}, bytes.NewReader(image))
}

func (s *server) readPublishedNews(w http.ResponseWriter, r *http.Request, query string, fields ...any) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return false
	}
	err = s.db.QueryRow(r.Context(), query, id).Scan(fields...)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return false
	}
	if err != nil {
		http.Error(w, "news unavailable", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (s *server) adminSaveNews(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	var id int64
	if r.Method == http.MethodPut {
		var err error
		id, err = strconv.ParseInt(r.PathValue("id"), 10, 32)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "invalid news ID")
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, newsFormLimit)
	if err := r.ParseMultipartForm(newsFormLimit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid news form or image exceeds 700 KiB")
		return
	}
	defer r.MultipartForm.RemoveAll()
	title := strings.TrimSpace(r.PostForm.Get("title"))
	body := strings.TrimSpace(r.PostForm.Get("body"))
	state := r.PostForm.Get("state")
	if title == "" || len(title) > 160 || body == "" || len(body) > 8000 || !utf8.ValidString(title+body) ||
		strings.ContainsRune(title+body, 0) || (state != "draft" && state != "published") {
		writeError(w, http.StatusBadRequest, "invalid title, article or publication state")
		return
	}
	image, err := newsImage(r)
	if err != nil || (id == 0 && image == nil) {
		writeError(w, http.StatusBadRequest, "upload a 486×405 PNG, at most 700 KiB")
		return
	}

	const authorized = `WITH administrator AS MATERIALIZED (
		SELECT id FROM users WHERE id=$1 AND administrator AND status='active' FOR UPDATE
	), authorized AS MATERIALIZED (
		SELECT s.user_id FROM sessions s JOIN administrator a ON a.id=s.user_id
		WHERE s.token_hash=$2 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp() FOR UPDATE OF s
	) `
	args := []any{actor, auth.TokenHash(bearer(r)), title, body, image, state == "published"}
	query := strings.TrimSpace(authorized) + `, saved AS (INSERT INTO whats_new_news (title,body,image_png,published_at,updated_by)
		SELECT $3,$4,$5,CASE WHEN $6 THEN now() END,user_id FROM authorized RETURNING id`
	if id != 0 {
		query = strings.TrimSpace(authorized) + `, saved AS (UPDATE whats_new_news SET title=$3,body=$4,image_png=COALESCE($5,image_png),
			published_at=CASE WHEN $6 THEN COALESCE(published_at,now()) END,updated_at=now(),updated_by=user_id
			FROM authorized WHERE id=$7 RETURNING id`
		args = append(args, id)
	}
	var savedID int32
	query += `), audited AS (INSERT INTO admin_audit(actor_id,action,reason)
		SELECT $1,'news.save','News '||id::text||': '||$3 FROM saved) SELECT id FROM saved`
	err = s.db.QueryRow(r.Context(), query, args...).Scan(&savedID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "news missing or session expired")
		return
	}
	if err != nil {
		s.logger.Error("save What's New article", "error", err)
		writeError(w, http.StatusServiceUnavailable, "could not save news")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int32{"id": savedID})
}

func newsImage(r *http.Request) ([]byte, error) {
	if len(r.MultipartForm.File["image"]) == 0 {
		return nil, nil
	}
	file, header, err := r.FormFile("image")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if header.Size > newsImageLimit {
		return nil, errors.New("image exceeds limit")
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width != 486 || config.Height != 405 {
		return nil, errors.New("invalid PNG dimensions")
	}
	input := bytes.NewReader(raw)
	if _, err := png.Decode(input); err != nil || input.Len() != 0 {
		return nil, errors.New("invalid PNG data")
	}
	return raw, nil
}
