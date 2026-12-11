package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/jackc/pgx/v5"
)

func (s *server) deliverToken(ctx context.Context, email, userID, purpose, subject string) error {
	token, err := auth.NewToken()
	if err != nil {
		return err
	}
	result, err := s.db.Exec(ctx, `INSERT INTO account_email_tokens(user_id,purpose,token_hash,expires_at)
VALUES($1,$2,$3,now()+CASE WHEN $2='verify' THEN interval '24 hours' ELSE interval '30 minutes' END)
ON CONFLICT (user_id,purpose) DO UPDATE SET token_hash=EXCLUDED.token_hash,issued_at=now(),expires_at=EXCLUDED.expires_at
WHERE account_email_tokens.issued_at<=now()-interval '2 minutes'`, userID, purpose, auth.TokenHash(token))
	if err != nil || result.RowsAffected() == 0 {
		return err
	}
	return s.mail.Send(ctx, email, subject, "One-time token: "+token)
}

func (s *server) resendEmail(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	if s.mail.Address == "" {
		writeError(w, http.StatusServiceUnavailable, "email delivery unavailable")
		return
	}
	var email string
	err := s.db.QueryRow(r.Context(), `SELECT email FROM users WHERE id=$1 AND status='active' AND email_verified_at IS NULL`, id).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read account")
		return
	}
	if err := s.deliverToken(r.Context(), email, id, "verify", "Verify PSN Reborn email"); err != nil {
		s.logger.Warn("verification email failed")
		writeError(w, http.StatusServiceUnavailable, "email delivery unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if len(request.Token) != 43 {
		writeError(w, http.StatusBadRequest, "invalid verification token")
		return
	}
	result, err := s.db.Exec(r.Context(), `WITH consumed AS (
DELETE FROM account_email_tokens WHERE token_hash=$1 AND purpose='verify' AND expires_at>clock_timestamp() RETURNING user_id
) UPDATE users SET email_verified_at=COALESCE(email_verified_at,now()) WHERE id IN (SELECT user_id FROM consumed) AND status='active'`, auth.TokenHash(request.Token))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not verify email")
		return
	}
	if result.RowsAffected() == 0 {
		writeError(w, http.StatusBadRequest, "invalid verification token")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) requestRecovery(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Email string `json:"email"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(request.Email))
	if len(email) == 0 || len(email) > 254 {
		writeError(w, http.StatusBadRequest, "invalid email")
		return
	}
	if s.mail.Address == "" {
		writeError(w, http.StatusServiceUnavailable, "email delivery unavailable")
		return
	}
	// Queue before looking up the account so SMTP latency cannot reveal it.
	select {
	case s.recoveryRequests <- email:
		w.WriteHeader(http.StatusAccepted)
	default:
		writeError(w, http.StatusServiceUnavailable, "email delivery busy")
	}
}

func (s *server) runRecoveryMail(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case email := <-s.recoveryRequests:
			var userID, address string
			err := s.db.QueryRow(ctx, `SELECT id,email FROM users WHERE email_normalized=$1 AND email_verified_at IS NOT NULL AND status='active'`, email).Scan(&userID, &address)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err == nil {
				err = s.deliverToken(ctx, address, userID, "reset", "Reset PSN Reborn password")
			}
			if err != nil && ctx.Err() == nil {
				s.logger.Warn("recovery email failed")
			}
		}
	}
}

func (s *server) completeRecovery(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Token    string `json:"token"`
		Password string `json:"new_password"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if len(request.Token) != 43 || len(request.Password) < 12 || len(request.Password) > 128 {
		writeError(w, http.StatusBadRequest, "invalid recovery request")
		return
	}
	if !s.acquirePasswordSlot(w) {
		return
	}
	hash, err := auth.HashPassword(request.Password)
	s.releasePasswordSlot()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not secure password")
		return
	}
	ctx := r.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not recover account")
		return
	}
	defer tx.Rollback(context.Background())
	var userID string
	err = tx.QueryRow(ctx, `WITH consumed AS (
DELETE FROM account_email_tokens WHERE token_hash=$1 AND purpose='reset' AND expires_at>clock_timestamp() RETURNING user_id
) UPDATE users SET password_hash=$2,account_epoch=account_epoch+1 WHERE id IN (SELECT user_id FROM consumed) AND status='active' AND email_verified_at IS NOT NULL RETURNING id`, auth.TokenHash(request.Token), hash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusBadRequest, "invalid recovery token")
		return
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, userID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not recover account")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
