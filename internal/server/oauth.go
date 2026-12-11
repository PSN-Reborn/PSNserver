package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/sessions"
	"github.com/jackc/pgx/v5"
)

var oauthScopes = []string{"profile", "friends", "messages", "trophies"}
var pkceVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

func oauthScopeForRequest(r *http.Request) string {
	switch r.Pattern {
	case "GET /v1/profile":
		return "profile"
	case "GET /v1/friends", "GET /v1/presence/{id}":
		return "friends"
	case "GET /v1/messages/unread", "GET /v1/messages/conversations/{id}", "POST /v1/messages", "POST /v1/messages/{id}/read":
		return "messages"
	case "GET /v1/trophies/{game}", "POST /v1/trophies/{game}/sync":
		return "trophies"
	default:
		return ""
	}
}

func validOAuthScopes(value string, allowed []string) ([]string, bool) {
	scopes := strings.Split(value, " ")
	if len(scopes) > len(oauthScopes) {
		return nil, false
	}
	slices.Sort(scopes)
	for i, scope := range scopes {
		if !slices.Contains(oauthScopes, scope) || !slices.Contains(allowed, scope) || (i > 0 && scopes[i-1] == scope) {
			return nil, false
		}
	}
	return scopes, true
}

func (s *server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	var request struct {
		ClientID     string `json:"client_id"`
		RedirectURI  string `json:"redirect_uri"`
		ResponseType string `json:"response_type"`
		Scope        string `json:"scope"`
		State        string `json:"state"`
		Challenge    string `json:"code_challenge"`
		Method       string `json:"code_challenge_method"`
		Approve      *bool  `json:"approve"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if request.ResponseType != "code" || len(request.State) > 512 || request.Approve == nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var allowedURIs, allowedScopes []string
	err := s.db.QueryRow(r.Context(), `SELECT redirect_uris,allowed_scopes FROM oauth_clients WHERE client_id=$1`, request.ClientID).Scan(&allowedURIs, &allowedScopes)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	location, err := url.Parse(request.RedirectURI)
	if err != nil || !slices.Contains(allowedURIs, request.RedirectURI) || !validRedirect(location) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	scopes, ok := validOAuthScopes(request.Scope, allowedScopes)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_scope")
		return
	}
	challenge, err := base64.RawURLEncoding.Strict().DecodeString(request.Challenge)
	if err != nil || len(request.Challenge) != 43 || len(challenge) != sha256.Size || request.Method != "S256" {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	values := location.Query()
	if request.State != "" {
		values.Set("state", request.State)
	}
	if *request.Approve {
		code, err := auth.NewToken()
		if err == nil {
			_, err = s.db.Exec(r.Context(), `INSERT INTO oauth_authorization_codes(code_hash,client_id,user_id,redirect_uri,scope,code_challenge,expires_at,account_epoch)
SELECT $1,$2,id,$4,$5,$6,now()+interval '60 seconds',account_epoch FROM users WHERE id=$3 AND status='active'`, auth.TokenHash(code), request.ClientID, userID, request.RedirectURI, scopes, request.Challenge)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "server_error")
			return
		}
		values.Set("code", code)
	} else {
		values.Set("error", "access_denied")
	}
	location.RawQuery = values.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, location.String(), http.StatusSeeOther)
}

func validRedirect(uri *url.URL) bool {
	if uri.Hostname() == "" || uri.User != nil || uri.Fragment != "" || uri.Opaque != "" {
		return false
	}
	if uri.Scheme != "https" && (uri.Scheme != "http" || (uri.Hostname() != "127.0.0.1" && uri.Hostname() != "::1")) {
		return false
	}
	query, err := url.ParseQuery(uri.RawQuery)
	return err == nil && !query.Has("code") && !query.Has("state") && !query.Has("error")
}

func oauthForm(w http.ResponseWriter, r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	if err := r.ParseForm(); err != nil || r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	for _, values := range r.PostForm {
		if len(values) != 1 {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return false
		}
	}
	return true
}

func (s *server) oauthClient(w http.ResponseWriter, r *http.Request) (string, []string, bool) {
	clientID := r.PostForm.Get("client_id")
	username, password, basic := r.BasicAuth()
	if basic {
		var usernameErr, passwordErr error
		username, usernameErr = url.QueryUnescape(username)
		password, passwordErr = url.QueryUnescape(password)
		if r.PostForm.Has("client_id") || usernameErr != nil || passwordErr != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return "", nil, false
		}
		clientID = username
	}
	var public bool
	var secretHash []byte
	var scopes []string
	err := s.db.QueryRow(r.Context(), `SELECT public_client,client_secret_hash,allowed_scopes FROM oauth_clients WHERE client_id=$1`, clientID).Scan(&public, &secretHash, &scopes)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusInternalServerError, "server_error")
		return "", nil, false
	}
	if err != nil || r.PostForm.Has("client_secret") || (public && r.Header.Get("Authorization") != "") || (!public && (!basic || subtle.ConstantTimeCompare(secretHash, auth.TokenHash(password)) != 1)) {
		w.Header().Set("WWW-Authenticate", `Basic realm="oauth"`)
		writeError(w, http.StatusUnauthorized, "invalid_client")
		return "", nil, false
	}
	return clientID, scopes, true
}

func (s *server) oauthToken(w http.ResponseWriter, r *http.Request) {
	if !oauthForm(w, r) {
		return
	}
	clientID, allowed, ok := s.oauthClient(w, r)
	if !ok {
		return
	}
	store := sessions.Store{Pool: s.db, AccessTTL: s.cfg.SessionTTL}
	var credentials sessions.Credentials
	var err error
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		credentials, err = s.exchangeCode(r.Context(), store, r.PostForm, clientID, allowed)
	case "urn:ietf:params:oauth:grant-type:device_code":
		credentials, err = s.exchangeDevice(r.Context(), store, r.PostForm.Get("device_code"), clientID, allowed)
	case "refresh_token":
		if r.PostForm.Has("scope") {
			writeError(w, http.StatusBadRequest, "invalid_scope")
			return
		}
		credentials, err = store.RotateOAuth(r.Context(), r.PostForm.Get("refresh_token"), clientID)
	default:
		writeError(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	var deviceError deviceGrantError
	if errors.As(err, &deviceError) {
		writeError(w, http.StatusBadRequest, string(deviceError))
		return
	}
	if errors.Is(err, sessions.ErrInvalid) {
		writeError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	if err != nil {
		s.logger.Error("OAuth exchange failed")
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, credentials)
}

func (s *server) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	if !oauthForm(w, r) {
		return
	}
	clientID, _, ok := s.oauthClient(w, r)
	if !ok {
		return
	}
	token := r.PostForm.Get("token")
	if token == "" {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if len(token) == 43 {
		_, err := s.db.Exec(r.Context(), `UPDATE sessions s SET revoked_at=now() WHERE s.oauth_client_id=$1 AND s.revoked_at IS NULL AND
(s.token_hash=$2 OR s.id=(SELECT session_id FROM session_refresh_tokens WHERE token_hash=$2))`, clientID, auth.TokenHash(token))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "server_error")
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (s *server) exchangeCode(ctx context.Context, store sessions.Store, form url.Values, clientID string, allowed []string) (sessions.Credentials, error) {
	code, verifier := form.Get("code"), form.Get("code_verifier")
	if len(code) != 43 || !pkceVerifier.MatchString(verifier) {
		return sessions.Credentials{}, sessions.ErrInvalid
	}
	hash := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(hash[:])
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return sessions.Credentials{}, err
	}
	defer tx.Rollback(context.Background())
	var userID string
	var scopes []string
	var epoch int64
	err = tx.QueryRow(ctx, `DELETE FROM oauth_authorization_codes WHERE code_hash=$1 AND client_id=$2 AND redirect_uri=$3 AND code_challenge=$4 AND expires_at>clock_timestamp() RETURNING user_id,scope,account_epoch`, auth.TokenHash(code), clientID, form.Get("redirect_uri"), challenge).Scan(&userID, &scopes, &epoch)
	if errors.Is(err, pgx.ErrNoRows) {
		return sessions.Credentials{}, sessions.ErrInvalid
	}
	if err != nil {
		return sessions.Credentials{}, err
	}
	if _, ok := validOAuthScopes(strings.Join(scopes, " "), allowed); !ok {
		return sessions.Credentials{}, sessions.ErrInvalid
	}
	credentials, err := store.IssueOAuth(ctx, tx, userID, clientID, scopes, epoch)
	if err != nil {
		return sessions.Credentials{}, err
	}
	return credentials, tx.Commit(ctx)
}
