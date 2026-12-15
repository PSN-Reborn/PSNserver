package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/jackc/pgx/v5"
)

var oauthClientID = regexp.MustCompile(`^[A-Za-z0-9._~-]{3,100}$`)

func (s *server) manageOAuthClient(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	clientID := r.PathValue("id")
	if !oauthClientID.MatchString(clientID) {
		writeError(w, http.StatusBadRequest, "invalid client ID")
		return
	}
	ctx := r.Context()
	var request struct {
		Name         string   `json:"name"`
		Public       *bool    `json:"public"`
		RedirectURIs []string `json:"redirect_uris"`
		Scopes       []string `json:"scopes"`
	}
	if r.Method == http.MethodPut {
		if !decodeJSON(w, r, &request) {
			return
		}
		request.Name = strings.TrimSpace(request.Name)
		if request.Name == "" || len(request.Name) > 160 || request.Public == nil || len(request.RedirectURIs) == 0 || len(request.RedirectURIs) > 20 {
			writeError(w, http.StatusBadRequest, "invalid client metadata")
			return
		}
		if scopes, valid := validOAuthScopes(strings.Join(request.Scopes, " "), oauthScopes); !valid || len(scopes) != len(request.Scopes) {
			writeError(w, http.StatusBadRequest, "invalid client scopes")
			return
		}
		for _, redirect := range request.RedirectURIs {
			uri, err := url.Parse(redirect)
			if err != nil || len(redirect) > 2048 || !validRedirect(uri) {
				writeError(w, http.StatusBadRequest, "invalid redirect URI")
				return
			}
		}
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "client management failed")
		return
	}
	defer tx.Rollback(context.Background())
	var administrator bool
	err = tx.QueryRow(ctx, `SELECT administrator AND status='active' FROM users WHERE id=$1 FOR UPDATE`, actor).Scan(&administrator)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !administrator) {
		writeError(w, http.StatusForbidden, "administrator privileges required")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "client management failed")
		return
	}
	var sessionID string
	err = tx.QueryRow(ctx, `SELECT id FROM sessions WHERE user_id=$1 AND token_hash=$2 AND oauth_client_id IS NULL AND revoked_at IS NULL AND expires_at>clock_timestamp() FOR UPDATE`, actor, auth.TokenHash(bearer(r))).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "client management failed")
		return
	}
	if r.Method == http.MethodDelete {
		_, err = tx.Exec(ctx, `WITH removed AS (DELETE FROM oauth_clients WHERE client_id=$1 RETURNING client_id)
			INSERT INTO admin_audit(actor_id,action,reason) SELECT $2,'oauth.delete',client_id FROM removed`, clientID, actor)
		if err != nil || tx.Commit(ctx) != nil {
			writeError(w, http.StatusInternalServerError, "could not remove client")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var secret string
	var hash []byte
	if !*request.Public {
		secret, err = auth.NewToken()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not generate client secret")
			return
		}
		hash = auth.TokenHash(secret)
	}
	result, err := tx.Exec(ctx, `INSERT INTO oauth_clients(client_id,client_secret_hash,name,redirect_uris,allowed_scopes,public_client) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, clientID, hash, request.Name, request.RedirectURIs, request.Scopes, *request.Public)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not register client")
		return
	}
	if result.RowsAffected() == 0 {
		writeError(w, http.StatusConflict, "client ID already registered")
		return
	}
	_, err = tx.Exec(ctx, `INSERT INTO admin_audit(actor_id,action,reason) VALUES($1,'oauth.create',$2)`, actor, clientID)
	if err != nil || tx.Commit(ctx) != nil {
		writeError(w, http.StatusInternalServerError, "could not register client")
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		ClientID string `json:"client_id"`
		Secret   string `json:"client_secret,omitempty"`
	}{ClientID: clientID, Secret: secret})
}
