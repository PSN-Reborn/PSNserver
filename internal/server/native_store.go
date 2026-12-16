package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

const swordfishPath = "/kamaji/api/swordfish/00_09_000/"
const swordfishService = "IP9100-NPIA00031_00"
const swordfishCookie = "__Secure-reborn-swordfish"

func (s *server) registerSwordfish(mux *http.ServeMux, signer *compat.NativeTicketSigner) {
	mux.HandleFunc("POST "+swordfishPath+"user/session", func(w http.ResponseWriter, r *http.Request) {
		s.createSwordfishSession(w, r, signer)
	})
	mux.HandleFunc("GET "+swordfishPath+"user/profile", s.swordfishProfile)
}

func (s *server) createSwordfishSession(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		writeError(w, http.StatusForbidden, "HTTPS required")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		writeError(w, http.StatusUnsupportedMediaType, "expected Store session form")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid Store session form")
		return
	}
	tickets := r.PostForm["ticket"]
	if len(tickets) != 1 || r.PostForm.Has("token") || len(tickets[0]) > base64.StdEncoding.EncodedLen(0x800) {
		writeError(w, http.StatusUnauthorized, "signed Store ticket required")
		return
	}
	now := time.Now().UTC()
	raw, err := base64.StdEncoding.Strict().DecodeString(tickets[0])
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid Store ticket")
		return
	}
	id, err := signer.Verify(raw, now)
	if err != nil || id.Service != swordfishService {
		writeError(w, http.StatusUnauthorized, "invalid Store ticket")
		return
	}
	token, err := auth.NewToken()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Store session unavailable")
		return
	}
	expires := time.UnixMilli(id.Expires).UTC()
	var created bool
	err = s.db.QueryRow(r.Context(), `WITH expired AS (
		SELECT token_hash FROM store_sessions WHERE expires_at<=now()
		ORDER BY expires_at LIMIT 64 FOR UPDATE SKIP LOCKED
	), cleanup AS (
		DELETE FROM store_sessions USING expired WHERE store_sessions.token_hash=expired.token_hash
	), active_user AS (
		SELECT id, account_epoch FROM users WHERE id=$1 AND account_epoch=$2 AND online_id=$3 AND status='active' FOR SHARE
	)
	INSERT INTO store_sessions(token_hash,user_id,account_epoch,expires_at)
	SELECT $4,id,account_epoch,$5 FROM active_user RETURNING true`,
		id.AccountID, id.Epoch, id.OnlineID, auth.TokenHash(token), expires).Scan(&created)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "invalid Store account")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Store session unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: swordfishCookie, Value: token, Path: swordfishPath,
		Expires: expires, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	accountBytes := sha256.Sum256([]byte(id.AccountID))
	writeJSON(w, http.StatusOK, map[string]any{
		"sessionUrl": "https://" + s.cfg.NativeProfileHost + swordfishPath,
		"accountId":  strconv.FormatUint(binary.BigEndian.Uint64(accountBytes[:8]), 10),
		"onlineId":   id.OnlineID,
		"country":    "US",
		"language":   "en",
		"timestamp":  now.Format(time.RFC3339),
		"currencies": []any{},
	})
}

func (s *server) swordfishProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		writeError(w, http.StatusForbidden, "HTTPS required")
		return
	}
	cookie, err := r.Cookie(swordfishCookie)
	if err != nil || len(cookie.Value) != 43 {
		writeError(w, http.StatusUnauthorized, "Store session required")
		return
	}
	var onlineID string
	err = s.db.QueryRow(r.Context(), `SELECT u.online_id FROM store_sessions s JOIN users u ON u.id=s.user_id
		WHERE s.token_hash=$1 AND s.expires_at>now() AND s.account_epoch=u.account_epoch AND u.status='active'`,
		auth.TokenHash(cookie.Value)).Scan(&onlineID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "Store session expired")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Store session unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"onlineid": onlineID})
}
