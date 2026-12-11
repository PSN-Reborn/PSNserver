package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

var onlineIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{2,15}$`)

type server struct {
	db            *pgxpool.Pool
	cfg           config.Config
	logger        *slog.Logger
	passwordSlots chan struct{}
	dummyHash     string
}
type registerRequest struct {
	OnlineID    string `json:"online_id"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}
type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	ClientID string `json:"client_id"`
}

func New(db *pgxpool.Pool, cfg config.Config, logger *slog.Logger) (http.Handler, error) {
	dummyHash, err := auth.HashPassword("unmatchable dummy verification value")
	if err != nil {
		return nil, err
	}
	s := &server{db: db, cfg: cfg, logger: logger, passwordSlots: make(chan struct{}, 2), dummyHash: dummyHash}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("POST /v1/auth/register", s.register)
	mux.HandleFunc("POST /v1/auth/login", s.login)
	mux.HandleFunc("POST /v1/auth/logout", s.logout)
	mux.HandleFunc("GET /v1/profile", s.profile)
	return requestLimit(mux), nil
}

func requestLimit(next http.Handler) http.Handler { return http.MaxBytesHandler(next, 1<<20) }
func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "operational"})
}
func (s *server) ready(w http.ResponseWriter, r *http.Request) {
	if err := s.db.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
func (s *server) status(w http.ResponseWriter, r *http.Request) { s.ready(w, r) }

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	var request registerRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	request.OnlineID = strings.TrimSpace(request.OnlineID)
	request.Email = strings.ToLower(strings.TrimSpace(request.Email))
	request.DisplayName = strings.TrimSpace(request.DisplayName)
	address, emailErr := mail.ParseAddress(request.Email)
	reserved := strings.Contains("|admin|administrator|system|support|moderator|sony|playstation|psn|", "|"+strings.ToLower(request.OnlineID)+"|")
	if !onlineIDPattern.MatchString(request.OnlineID) || reserved || len(request.Password) < 12 || len(request.Password) > 128 || emailErr != nil || address.Address != request.Email || len(request.Email) > 254 || request.DisplayName == "" || len(request.DisplayName) > 64 {
		writeError(w, http.StatusBadRequest, "invalid registration fields")
		return
	}
	if !s.acquirePasswordSlot(w) {
		return
	}
	defer s.releasePasswordSlot()
	hash, err := auth.HashPassword(request.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not secure password")
		return
	}
	id, err := auth.NewID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create account")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "could not create account")
		return
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(r.Context(), `INSERT INTO users(id, online_id, online_id_normalized, email, email_normalized, password_hash, display_name) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, request.OnlineID, strings.ToLower(request.OnlineID), request.Email, request.Email, hash, request.DisplayName)
	if err != nil {
		if database.IsUniqueViolation(err) {
			writeError(w, http.StatusConflict, "email or online ID already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "could not create account")
		return
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO profiles(user_id) VALUES($1)`, id); err != nil {
		writeError(w, 500, "could not create account")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "could not create account")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id, "online_id": request.OnlineID, "display_name": request.DisplayName})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	request.Email = strings.ToLower(strings.TrimSpace(request.Email))
	if request.ClientID == "" {
		request.ClientID = "unknown"
	}
	if len(request.Password) > 128 || len(request.Email) > 254 || len(request.ClientID) > 64 {
		writeError(w, 400, "invalid login fields")
		return
	}
	if !s.acquirePasswordSlot(w) {
		return
	}
	defer s.releasePasswordSlot()
	var id, hash, status string
	err := s.db.QueryRow(r.Context(), `SELECT id, password_hash, status FROM users WHERE email_normalized=$1`, request.Email).Scan(&id, &hash, &status)
	if err != nil {
		hash = s.dummyHash
	}
	valid := auth.VerifyPassword(request.Password, hash)
	if err != nil || !valid || status != "active" {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	token, err := auth.NewToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	sessionID, err := auth.NewID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	_, err = s.db.Exec(r.Context(), `INSERT INTO sessions(id,user_id,token_hash,client_id,expires_at) VALUES($1,$2,$3,$4,$5)`, sessionID, id, auth.TokenHash(token), request.ClientID, time.Now().Add(s.cfg.SessionTTL))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": int(s.cfg.SessionTTL.Seconds())})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	if token == "" {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}
	result, err := s.db.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL`, auth.TokenHash(token))
	if err != nil || result.RowsAffected() != 1 {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) profile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	var onlineID, displayName, description string
	var created time.Time
	if err := s.db.QueryRow(r.Context(), `SELECT u.online_id,u.display_name,p.description,u.created_at FROM users u JOIN profiles p ON p.user_id=u.id WHERE u.id=$1`, id).Scan(&onlineID, &displayName, &description, &created); err != nil {
		writeError(w, http.StatusNotFound, "profile not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"online_id": onlineID, "display_name": displayName, "description": description, "created_at": created})
}
func (s *server) authenticate(r *http.Request) (string, bool) {
	token := bearer(r)
	if token == "" {
		return "", false
	}
	var id string
	err := s.db.QueryRow(r.Context(), `SELECT user_id FROM sessions u JOIN users ON users.id=u.user_id WHERE u.token_hash=$1 AND u.revoked_at IS NULL AND u.expires_at>now() AND users.status='active'`, auth.TokenHash(token)).Scan(&id)
	return id, err == nil
}
func bearer(r *http.Request) string {
	value := r.Header.Get("Authorization")
	if len(value) < 8 || !strings.EqualFold(value[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(value[7:])
}
func decodeJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeError(w, 400, "expected one JSON value")
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write response failed", "error", err)
	}
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (s *server) acquirePasswordSlot(w http.ResponseWriter) bool {
	select {
	case s.passwordSlots <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "authentication busy")
		return false
	}
}

func (s *server) releasePasswordSlot() { <-s.passwordSlots }
