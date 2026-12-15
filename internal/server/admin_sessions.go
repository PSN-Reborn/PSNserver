package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
)

func (s *server) adminRevokeSessions(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	target := r.PathValue("id")
	var input struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	input.Reason = strings.TrimSpace(input.Reason)
	if !validUserID(target) || target == actor || len(input.Reason) == 0 || len(input.Reason) > 500 {
		writeError(w, 400, "invalid session revocation")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 503, "session revocation unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	// Match moderation lock order and serialize concurrent privilege changes.
	rows, err := tx.Query(r.Context(), `SELECT id FROM users WHERE id IN ($1,$2) ORDER BY id FOR UPDATE`, actor, target)
	if err != nil {
		writeError(w, 503, "session revocation unavailable")
		return
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		writeError(w, 503, "session revocation unavailable")
		return
	}
	var allowed bool
	err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.id=$1 AND u.administrator AND u.status='active' AND s.token_hash=$2 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp())`, actor, auth.TokenHash(bearer(r))).Scan(&allowed)
	if err != nil || !allowed {
		writeError(w, 403, "administrator session required")
		return
	}
	result, err := tx.Exec(r.Context(), `UPDATE users SET account_epoch=account_epoch+1 WHERE id=$1 AND NOT administrator`, target)
	if err != nil {
		writeError(w, 503, "session revocation unavailable")
		return
	}
	if result.RowsAffected() != 1 {
		writeError(w, 409, "account missing or protected")
		return
	}
	_, err = tx.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, target)
	if err == nil {
		_, err = tx.Exec(r.Context(), `INSERT INTO admin_audit(actor_id,target_id,action,reason) VALUES($1,$2,'sessions.revoke',$3)`, actor, target, input.Reason)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, 503, "session revocation unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) restoreExpiredSuspensions(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `WITH restored AS (
		UPDATE users SET status='active',suspended_until=NULL,account_epoch=account_epoch+1
		WHERE status='suspended' AND suspended_until<=clock_timestamp() RETURNING id
	) INSERT INTO admin_audit(target_id,action,reason) SELECT id,'account.expired','Timed suspension expired' FROM restored`)
	return err
}

func (s *server) expireSuspensions(ctx context.Context) {
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	for {
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := s.restoreExpiredSuspensions(check)
		cancel()
		if err != nil && ctx.Err() == nil {
			s.logger.Error("timed suspension expiry failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
