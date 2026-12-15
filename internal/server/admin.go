package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/jackc/pgx/v5"
)

func (s *server) moderateAccount(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	target := strings.ToLower(r.PathValue("id"))
	var request struct {
		Status string     `json:"status"`
		Reason string     `json:"reason"`
		Until  *time.Time `json:"until,omitempty"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Until != nil && (request.Status != "suspended" || !request.Until.After(time.Now()) || request.Until.After(time.Now().Add(366*24*time.Hour))) {
		writeError(w, http.StatusBadRequest, "invalid suspension expiry")
		return
	}
	if !validUserID(target) || target == actor || request.Reason == "" || len(request.Reason) > 500 ||
		(request.Status != "active" && request.Status != "suspended" && request.Status != "banned") {
		writeError(w, http.StatusBadRequest, "invalid moderation request")
		return
	}
	ctx := r.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "moderation failed")
		return
	}
	defer tx.Rollback(context.Background())
	status, err := moderate(ctx, tx, actor, target, auth.TokenHash(bearer(r)), request.Status, request.Reason)
	if err == nil && status == http.StatusNoContent {
		_, err = tx.Exec(ctx, `UPDATE users SET suspended_until=$2 WHERE id=$1`, target, request.Until)
		if err == nil {
			reason := request.Reason
			if request.Until != nil {
				reason += " · until " + request.Until.UTC().Format(time.RFC3339)
			}
			_, err = tx.Exec(ctx, `INSERT INTO admin_audit(actor_id,target_id,action,reason) VALUES($1,$2,$3,$4)`, actor, target, "account."+request.Status, reason)
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		s.logger.Error("moderation transaction failed")
		writeError(w, http.StatusInternalServerError, "moderation failed")
		return
	}
	switch status {
	case http.StatusForbidden:
		writeError(w, status, "administrator privileges required")
	case http.StatusNotFound:
		writeError(w, status, "account not found")
	default:
		w.WriteHeader(status)
	}
}

func moderate(ctx context.Context, tx pgx.Tx, actor, target string, tokenHash []byte, status, reason string) (int, error) {
	// Serialize privilege checks with account status changes. Lock in UUID order.
	rows, err := tx.Query(ctx, `SELECT id,administrator,status FROM users WHERE id IN ($1,$2) ORDER BY id FOR UPDATE`, actor, target)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var authorized, targetAdmin bool
	var previous string
	for rows.Next() {
		var id, current string
		var admin bool
		if err := rows.Scan(&id, &admin, &current); err != nil {
			return 0, err
		}
		if id == actor {
			authorized = admin && current == "active"
		} else {
			targetAdmin, previous = admin, current
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if !authorized || targetAdmin {
		return http.StatusForbidden, nil
	}
	var sessionID string
	err = tx.QueryRow(ctx, `SELECT id FROM sessions WHERE user_id=$1 AND token_hash=$2 AND oauth_client_id IS NULL AND revoked_at IS NULL AND expires_at>clock_timestamp() FOR UPDATE`, actor, tokenHash).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return http.StatusForbidden, nil
	}
	if err != nil {
		return 0, err
	}
	if previous == "" {
		return http.StatusNotFound, nil
	}
	if previous == status {
		return http.StatusNoContent, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status=$2,account_epoch=account_epoch+1 WHERE id=$1`, target, status); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, target); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO moderation_actions(actor_id,target_id,previous_status,status,reason) VALUES($1,$2,$3,$4,$5)`, actor, target, previous, status, reason)
	return http.StatusNoContent, err
}
