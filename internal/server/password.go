package server

import (
	"context"
	"net/http"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
)

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	var request struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if len(request.CurrentPassword) > 128 || len(request.NewPassword) < 12 || len(request.NewPassword) > 128 {
		writeError(w, http.StatusBadRequest, "invalid password length")
		return
	}
	if !s.acquirePasswordSlot(w) {
		return
	}
	defer s.releasePasswordSlot()
	var previousHash string
	if err := s.db.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id=$1`, id).Scan(&previousHash); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read account")
		return
	}
	if !auth.VerifyPassword(request.CurrentPassword, previousHash) {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	newHash, err := auth.HashPassword(request.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not secure password")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not change password")
		return
	}
	defer tx.Rollback(context.Background())
	// Compare-and-swap prevents two concurrent changes from overwriting each
	// other after both verified the previous password outside the transaction.
	result, err := tx.Exec(r.Context(), `UPDATE users SET password_hash=$1,account_epoch=account_epoch+1 WHERE id=$2 AND password_hash=$3 AND status='active'`, newHash, id, previousHash)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not change password")
		return
	}
	if result.RowsAffected() != 1 {
		writeError(w, http.StatusConflict, "account changed; authenticate again")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not revoke sessions")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not commit password change")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
