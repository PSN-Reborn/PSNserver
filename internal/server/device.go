package server

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/sessions"
	"github.com/jackc/pgx/v5"
)

const deviceCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

var deviceCodeEncoding = base32.NewEncoding(deviceCodeAlphabet).WithPadding(base32.NoPadding)
var deviceUserCode = regexp.MustCompile(`^[` + deviceCodeAlphabet + `]{8}$`)

type deviceGrantError string

func (e deviceGrantError) Error() string { return string(e) }

func (s *server) deviceAuthorize(w http.ResponseWriter, r *http.Request) {
	if !oauthForm(w, r) {
		return
	}
	clientID, allowed, ok := s.oauthClient(w, r)
	if !ok {
		return
	}
	if s.cfg.DeviceVerificationURI == "" {
		writeError(w, http.StatusServiceUnavailable, "temporarily_unavailable")
		return
	}
	scopes, ok := validOAuthScopes(r.PostForm.Get("scope"), allowed)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_scope")
		return
	}
	device, err := auth.NewToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	var raw [5]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	code := deviceCodeEncoding.EncodeToString(raw[:])
	_, err = s.db.Exec(r.Context(), `INSERT INTO oauth_device_grants(device_hash,user_code_hash,client_id,scopes,expires_at,poll_after)
VALUES($1,$2,$3,$4,now()+interval '10 minutes',now()+interval '5 seconds')`, auth.TokenHash(device), auth.TokenHash(code), clientID, scopes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code": device, "user_code": code[:4] + "-" + code[4:], "verification_uri": s.cfg.DeviceVerificationURI,
		"expires_in": 600, "interval": 5,
	})
}

func canonicalUserCode(value string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(value), "-", ""))
}

func (s *server) deviceDetails(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticate(r); !ok {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	code := canonicalUserCode(r.URL.Query().Get("user_code"))
	if !deviceUserCode.MatchString(code) {
		writeError(w, http.StatusBadRequest, "invalid user code")
		return
	}
	var clientID, name string
	var scopes []string
	err := s.db.QueryRow(r.Context(), `SELECT c.client_id,c.name,g.scopes FROM oauth_device_grants g JOIN oauth_clients c USING(client_id)
WHERE g.user_code_hash=$1 AND g.status='pending' AND g.expires_at>now()`, auth.TokenHash(code)).Scan(&clientID, &name, &scopes)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "device request unavailable")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"client_id": clientID, "name": name, "scopes": scopes})
}

func (s *server) deviceConsent(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	var request struct {
		UserCode string `json:"user_code"`
		ClientID string `json:"client_id"`
		Approve  *bool  `json:"approve"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	code := canonicalUserCode(request.UserCode)
	if !deviceUserCode.MatchString(code) || request.Approve == nil || request.ClientID == "" {
		writeError(w, http.StatusBadRequest, "invalid device decision")
		return
	}
	decision := "denied"
	var user *string
	if *request.Approve {
		decision, user = "approved", &userID
	}
	result, err := s.db.Exec(r.Context(), `UPDATE oauth_device_grants SET status=$1,user_id=$2,account_epoch=(SELECT account_epoch FROM users WHERE id=$2)
WHERE user_code_hash=$3 AND client_id=$4 AND status='pending' AND expires_at>clock_timestamp()`, decision, user, auth.TokenHash(code), request.ClientID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	if result.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "device request unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) exchangeDevice(ctx context.Context, store sessions.Store, code, clientID string, allowed []string) (sessions.Credentials, error) {
	if len(code) != 43 {
		return sessions.Credentials{}, sessions.ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return sessions.Credentials{}, err
	}
	defer tx.Rollback(context.Background())
	hash := auth.TokenHash(code)
	var status string
	var userID *string
	var scopes []string
	var epoch *int64
	var expired, early bool
	err = tx.QueryRow(ctx, `SELECT status,user_id,scopes,account_epoch,expires_at<=clock_timestamp(),poll_after>clock_timestamp()
FROM oauth_device_grants WHERE device_hash=$1 AND client_id=$2 FOR UPDATE`, hash, clientID).Scan(&status, &userID, &scopes, &epoch, &expired, &early)
	if errors.Is(err, pgx.ErrNoRows) {
		return sessions.Credentials{}, sessions.ErrInvalid
	}
	if err != nil {
		return sessions.Credentials{}, err
	}
	if expired {
		return sessions.Credentials{}, deviceGrantError("expired_token")
	}
	if status == "denied" {
		return sessions.Credentials{}, deviceGrantError("access_denied")
	}
	if early || status == "pending" {
		delay, outcome := 0, deviceGrantError("authorization_pending")
		if early {
			delay, outcome = 5, deviceGrantError("slow_down")
		}
		if _, err := tx.Exec(ctx, `UPDATE oauth_device_grants SET interval_seconds=interval_seconds+$2,
poll_after=clock_timestamp()+make_interval(secs => interval_seconds+$2) WHERE device_hash=$1`, hash, delay); err != nil {
			return sessions.Credentials{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return sessions.Credentials{}, err
		}
		return sessions.Credentials{}, outcome
	}
	if _, ok := validOAuthScopes(strings.Join(scopes, " "), allowed); !ok {
		return sessions.Credentials{}, sessions.ErrInvalid
	}
	if _, err := tx.Exec(ctx, `DELETE FROM oauth_device_grants WHERE device_hash=$1`, hash); err != nil {
		return sessions.Credentials{}, err
	}
	credentials, err := store.IssueOAuth(ctx, tx, *userID, clientID, scopes, *epoch)
	if err != nil {
		return sessions.Credentials{}, err
	}
	return credentials, tx.Commit(ctx)
}
