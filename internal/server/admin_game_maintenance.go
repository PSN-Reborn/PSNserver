package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
)

func (s *server) gameAvailable(service string) func(*http.Request, string) bool {
	return func(r *http.Request, title string) bool {
		var maintenance bool
		err := s.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM game_maintenance WHERE title_id=$1 AND service=$2 AND enabled)`, title, service).Scan(&maintenance)
		return err == nil && !maintenance
	}
}

func (s *server) adminGameMaintenance(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	var input struct {
		Service string `json:"service"`
		Enabled *bool  `json:"enabled"`
		Reason  string `json:"reason"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	title := r.PathValue("id")
	input.Reason = strings.TrimSpace(input.Reason)
	matching, ranking := s.cfg.MatchingTitles, s.cfg.RankingTitles
	if state := s.registryAdmin; state != nil {
		state.mu.Lock()
		matching, ranking = state.registry.DiscoveryTitles()
		state.mu.Unlock()
	}
	titles := matching
	if input.Service == "ranking" {
		titles = ranking
	} else if input.Service != "matching" {
		writeError(w, 400, "invalid service")
		return
	}
	if input.Enabled == nil || len(input.Reason) == 0 || len(input.Reason) > 500 || !slices.Contains(titles, title) {
		writeError(w, 400, "invalid maintenance request")
		return
	}
	result, err := s.db.Exec(r.Context(), `WITH administrator AS MATERIALIZED (
	 SELECT id FROM users WHERE id=$1 AND administrator AND status='active' FOR UPDATE
	), authorized AS MATERIALIZED (
	 SELECT s.user_id FROM sessions s JOIN administrator a ON a.id=s.user_id WHERE s.token_hash=$2 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp() FOR UPDATE OF s
	), changed AS (
	 INSERT INTO game_maintenance(title_id,service,enabled,reason,updated_by) SELECT $3,$4,$5,$6,user_id FROM authorized
	 ON CONFLICT(title_id,service) DO UPDATE SET enabled=excluded.enabled,reason=excluded.reason,updated_by=excluded.updated_by,updated_at=now() RETURNING title_id
	) INSERT INTO admin_audit(actor_id,action,reason) SELECT $1,'game.maintenance',$3||' / '||$4||' / '||$5::text||': '||$6 FROM changed`, actor, auth.TokenHash(bearer(r)), title, input.Service, *input.Enabled, input.Reason)
	if err != nil {
		writeError(w, 503, "maintenance update failed")
		return
	}
	if result.RowsAffected() != 1 {
		writeError(w, 409, "administrator session expired")
		return
	}
	w.WriteHeader(204)
}
