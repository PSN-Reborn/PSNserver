package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// This adapter uses a dedicated read-only database role. Never return room
// secrets, opaque payloads or peer network endpoints to the browser.
func (s *server) adminRoomCount(ctx context.Context) *int64 {
	if s.cfg.AdminMatchmakingDatabaseURL == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, s.cfg.AdminMatchmakingDatabaseURL)
	if err != nil {
		return nil
	}
	defer conn.Close(ctx)
	var count int64
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE updated + ttl_seconds * interval '1 second' > now()`).Scan(&count); err != nil {
		return nil
	}
	return &count
}

func (s *server) adminGameRooms(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	if s.cfg.AdminMatchmakingDatabaseURL == "" {
		writeError(w, 503, "Источник комнат не подключён")
		return
	}
	page := 0
	if value := r.URL.Query().Get("page"); value != "" {
		var err error
		page, err = strconv.Atoi(value)
		if err != nil || page < 0 || page > 10000 {
			writeError(w, 400, "invalid page")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, s.cfg.AdminMatchmakingDatabaseURL)
	if err != nil {
		writeError(w, 503, "Rooms unavailable")
		return
	}
	defer conn.Close(context.Background())
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		writeError(w, 503, "Rooms unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	rows, err := tx.Query(ctx, `SELECT json_build_object('id',s.id,'title',s.title_key,'kind',s.kind,'host',s.owner_id,'max_members',s.max_members,'open',s.is_open,'created_at',s.created,
	'members',coalesce((SELECT json_agg(json_build_object('id',m.account_id,'name',m.display_name,'joined_at',m.joined)) FROM members m WHERE m.session_id=s.id),'[]'::json))
	FROM sessions s WHERE s.updated + s.ttl_seconds * interval '1 second' > now() ORDER BY s.created DESC,s.id LIMIT 51 OFFSET $1`, page*50)
	if err != nil {
		writeError(w, 503, "Rooms unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var item json.RawMessage
		if rows.Scan(&item) != nil {
			writeError(w, 503, "Rooms unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "Rooms unavailable")
		return
	}
	more := len(items) > 50
	if more {
		items = items[:50]
	}
	writeJSON(w, 200, map[string]any{"items": items, "has_more": more})
}
