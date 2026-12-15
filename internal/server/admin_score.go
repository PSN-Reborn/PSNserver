package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (s *server) adminScoreEntries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	if s.cfg.AdminScoreDatabaseURL == "" {
		writeError(w, 503, "score moderation is not configured")
		return
	}
	offset := 0
	if value := r.URL.Query().Get("offset"); value != "" {
		var err error
		offset, err = strconv.Atoi(value)
		if err != nil || offset < 0 || offset > 1000000 {
			writeError(w, 400, "invalid offset")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, s.cfg.AdminScoreDatabaseURL)
	if err != nil {
		writeError(w, 503, "score reader unavailable")
		return
	}
	defer conn.Close(context.Background())
	rows, err := conn.Query(ctx, `SELECT json_build_object('title',title_key,'board',board_id,'account',account,'sub',sub,'score',score::text,'updated',updated,'display_name',display_name) FROM public.entries ORDER BY title_key,board_id,account,sub LIMIT 51 OFFSET $1`, offset)
	if err != nil {
		writeError(w, 503, "score reader unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var item json.RawMessage
		if err = rows.Scan(&item); err != nil {
			writeError(w, 503, "score reader unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "score reader unavailable")
		return
	}
	hasMore := len(items) > 50
	if hasMore {
		items = items[:50]
	}
	writeJSON(w, 200, map[string]any{"items": items, "has_more": hasMore, "offset": offset})
}

// Score deletion and its authoritative audit commit in the same Score DB
// transaction. The main DB transaction holds administrator/session locks until
// that transaction finishes; account/session revocation cannot race this check.
func (s *server) adminDeleteScore(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	var input struct {
		Title   string    `json:"title"`
		Board   string    `json:"board"`
		Account string    `json:"account"`
		Sub     int32     `json:"sub"`
		Score   string    `json:"score"`
		Updated time.Time `json:"updated"`
		Reason  string    `json:"reason"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	score, err := strconv.ParseInt(input.Score, 10, 64)
	input.Reason = strings.TrimSpace(input.Reason)
	var account pgtype.UUID
	if err != nil || account.Scan(input.Account) != nil || !account.Valid || input.Title == "" || len(input.Title) > 200 || input.Board == "" || len(input.Board) > 200 || input.Updated.IsZero() || len(input.Reason) == 0 || len(input.Reason) > 500 {
		writeError(w, 400, "invalid score moderation request")
		return
	}
	if s.cfg.AdminScoreDatabaseURL == "" {
		writeError(w, 503, "score moderation is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "moderation authorization unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	var id string
	err = tx.QueryRow(ctx, `SELECT u.id FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.id=$1 AND u.administrator AND u.status='active' AND s.token_hash=$2 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp() FOR NO KEY UPDATE OF u,s`, actor, auth.TokenHash(bearer(r))).Scan(&id)
	if err != nil {
		writeError(w, 403, "administrator session required")
		return
	}
	conn, err := pgx.Connect(ctx, s.cfg.AdminScoreDatabaseURL)
	if err != nil {
		writeError(w, 503, "score moderation unavailable")
		return
	}
	defer conn.Close(context.Background())
	var auditID *int64
	err = conn.QueryRow(ctx, `SELECT public.admin_delete_score($1,$2,$3,$4,$5,$6,$7,$8)`, actor, input.Reason, input.Title, input.Board, input.Account, input.Sub, score, input.Updated).Scan(&auditID)
	if err != nil {
		writeError(w, 503, "score moderation outcome uncertain; inspect score audit before retrying")
		return
	}
	if auditID == nil {
		writeError(w, 409, "score changed or no longer exists")
		return
	}
	writeJSON(w, 200, map[string]any{"state": "deleted", "audit_id": *auditID})
}
