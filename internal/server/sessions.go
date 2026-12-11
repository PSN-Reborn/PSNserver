package server

import (
	"errors"
	"net/http"

	"github.com/PSN-Reborn/PSNserver/internal/sessions"
)

func (s *server) refreshSession(w http.ResponseWriter, r *http.Request) {
	var request struct {
		RefreshToken string `json:"refresh_token"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	credentials, err := (sessions.Store{Pool: s.db, AccessTTL: s.cfg.SessionTTL}).Rotate(r.Context(), request.RefreshToken)
	if errors.Is(err, sessions.ErrInvalid) {
		writeError(w, http.StatusUnauthorized, "invalid refresh credential")
		return
	}
	if err != nil {
		s.logger.Error("session refresh failed")
		writeError(w, http.StatusInternalServerError, "session refresh failed")
		return
	}
	writeJSON(w, http.StatusOK, credentials)
}

func (s *server) revokeAllSessions(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	if _, err := s.db.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not revoke sessions")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
