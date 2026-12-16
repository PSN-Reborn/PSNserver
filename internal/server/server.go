package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/PSN-Reborn/PSNserver/internal/mailer"
	"github.com/PSN-Reborn/PSNserver/internal/realtime"
	"github.com/PSN-Reborn/PSNserver/internal/sessions"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var onlineIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{2,15}$`)

type server struct {
	db               *pgxpool.Pool
	cfg              config.Config
	logger           *slog.Logger
	passwordSlots    chan struct{}
	dummyHash        string
	hub              *realtime.Hub
	nativeEvents     *realtime.Hub
	nativeRooms      nativeRoomRegistry
	nativeGames      nativeGameRegistry
	shutdown         context.Context
	socketSlots      chan struct{}
	mail             mailer.SMTP
	recoveryRequests chan string
	requestMetrics   requestMetrics
	registryAdmin    *registryAdministration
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
type profileUpdateRequest struct {
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Privacy     string `json:"privacy"`
}
type friendRequest struct {
	OnlineID string `json:"online_id"`
}

func New(shutdown context.Context, db *pgxpool.Pool, cfg config.Config, logger *slog.Logger) (http.Handler, error) {
	dummyHash, err := auth.HashPassword("unmatchable dummy verification value")
	if err != nil {
		return nil, err
	}
	s := &server{db: db, cfg: cfg, logger: logger, passwordSlots: make(chan struct{}, 2), dummyHash: dummyHash, hub: realtime.NewHub(), nativeEvents: realtime.NewHub(), shutdown: shutdown, socketSlots: make(chan struct{}, 256), mail: mailer.SMTP{Address: cfg.SMTPAddress, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.SMTPFrom}}
	if err := s.initRegistryAdministration(shutdown); err != nil {
		return nil, err
	}
	go s.expireSuspensions(shutdown)
	if s.mail.Address != "" {
		s.recoveryRequests = make(chan string, 64)
		go s.runRecoveryMail(shutdown)
	}
	mux := http.NewServeMux()
	compat.RegisterXMBResourcesWithNews(mux, cfg.BasicResourceKey, s.whatsNewTiles)
	mux.HandleFunc("GET /nsx/whatsnew/news/{id}", s.serveNews)
	mux.HandleFunc("GET /nsx/whatsnew/news/{id}/image", s.serveNewsImage)
	mux.HandleFunc("GET /nsx/whatsnew/news/{id}/{revision}/tile.png", s.serveNewsImage)
	if s.registryAdmin != nil {
		for _, path := range []string{"GET /np/resource/trophy/trophy-status.xml", "GET /np/resource/report/report-status.xml", "GET /np/resource/title/{title}/matching/{resource}", "GET /np/resource/title/{title}/ranking/{resource}"} {
			mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { s.registryAdmin.discovery.Load().ServeHTTP(w, r) })
		}
	} else {
		compat.RegisterDiscoveryResourcesWithPolicy(mux, cfg.TrophyResourceKey, cfg.MatchingResourceKey,
			cfg.TrophyServiceHost, cfg.MatchingAgentHost, cfg.MatchingAgentPort, s.gameAvailable("matching"), cfg.MatchingTitles...)
		compat.RegisterRankingDiscoveryWithPolicy(mux, cfg.RankingServiceHost, cfg.RankingResourceKey, s.gameAvailable("ranking"), cfg.RankingTitles...)
	}
	if cfg.NativeTicketKeyPath != "" {
		signer, err := compat.LoadNativeTicketSigner(cfg.NativeTicketKeyPath)
		if err != nil {
			return nil, err
		}
		if cfg.NativeXMPPAddr != "" {
			if err := s.startNativeXMPP(signer); err != nil {
				return nil, err
			}
		}
		compat.RegisterNativeWithCAM(mux, signer, s.nativeAuthenticate, s.nativeRegistration(), compat.NativeCAM{
			Preferences: s.nativeAccountPreferences,
			Name:        s.nativeAccountName,
			Address:     s.nativeAccountAddress,
		})
		if cfg.NativeProfileHost != "" {
			s.registerSwordfish(mux, signer)
		}
		mux.HandleFunc("POST /basic_view/sec/get_self_profile", func(w http.ResponseWriter, r *http.Request) {
			s.nativeSelfProfile(w, r, signer)
		})
		mux.HandleFunc("POST /basic_update/sec/update_self_profile", func(w http.ResponseWriter, r *http.Request) {
			s.nativeUpdateSelfProfile(w, r, signer)
		})
		mux.HandleFunc("POST /basic_view/func/get_profile", s.nativePublicProfile)
		if cfg.NativeAvatarPath != "" {
			avatar, err := loadNativeDefaultAvatar(cfg.NativeAvatarPath)
			if err != nil {
				return nil, err
			}
			mux.HandleFunc("GET "+nativeDefaultAvatarPath, avatar)
		}
		if cfg.TrophyServiceHost != "" {
			compat.RegisterSearchDiscovery(mux, cfg.TrophyServiceHost, cfg.BasicResourceKey)
		}
		mux.HandleFunc("POST /basic_view/func/search_jid", s.nativeSearchJID)
		if cfg.NativeProfileHost != "" && len(cfg.ReportResourceKey) == 20 {
			compat.RegisterReportDiscovery(mux, cfg.NativeProfileHost, cfg.ReportResourceKey)
		}
		mux.HandleFunc("POST /report/sec/send_griefreport", func(w http.ResponseWriter, r *http.Request) {
			s.nativeReportMessage(w, r, signer)
		})
		mux.HandleFunc("POST /trophy/sec/sync_trophies", func(w http.ResponseWriter, r *http.Request) {
			s.nativeSyncTrophies(w, r, signer)
		})
		for _, route := range []string{"get_multi_user_info_privacy", "get_title_list_privacy", "get_modified_title_privacy", "get_latest_trophies_privacy", "get_trophies_privacy"} {
			mux.HandleFunc("POST /trophy/sec/"+route, func(w http.ResponseWriter, r *http.Request) {
				s.nativeTrophyRead(w, r, signer, route)
			})
		}
		for operation, element := range map[string]string{"update_ptl": "userplaytime", "update_ci": "consoleinfo", "update_mi": "mediainfo"} {
			mux.HandleFunc("POST /basic_update/sec/"+operation, func(w http.ResponseWriter, r *http.Request) {
				s.nativeAcknowledge(w, r, signer, element)
			})
		}
	} else {
		compat.RegisterNative(mux, nil, nil)
	}
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("PATCH /v1/admin/users/{id}/status", s.moderateAccount)
	s.registerAdminPanel(mux)
	mux.HandleFunc("PUT /v1/admin/oauth/clients/{id}", s.manageOAuthClient)
	mux.HandleFunc("DELETE /v1/admin/oauth/clients/{id}", s.manageOAuthClient)
	mux.HandleFunc("POST /v1/auth/register", s.register)
	mux.HandleFunc("POST /v1/auth/login", s.login)
	mux.HandleFunc("POST /v1/auth/logout", s.logout)
	mux.HandleFunc("POST /v1/auth/refresh", s.refreshSession)
	mux.HandleFunc("POST /v1/auth/password", s.changePassword)
	mux.HandleFunc("POST /v1/auth/email/verify", s.verifyEmail)
	mux.HandleFunc("POST /v1/auth/email/resend", s.resendEmail)
	mux.HandleFunc("POST /v1/auth/recovery/request", s.requestRecovery)
	mux.HandleFunc("POST /v1/auth/recovery/complete", s.completeRecovery)
	mux.HandleFunc("POST /v1/oauth/authorize", s.oauthAuthorize)
	mux.HandleFunc("GET /v1/oauth/authorize", s.oauthAuthorizeGet)
	mux.HandleFunc("POST /v1/oauth/token", s.oauthToken)
	mux.HandleFunc("POST /v1/oauth/revoke", s.oauthRevoke)
	mux.HandleFunc("POST /v1/oauth/device/authorize", s.deviceAuthorize)
	mux.HandleFunc("POST /v1/oauth/device/consent", s.deviceConsent)
	mux.HandleFunc("GET /v1/oauth/device/consent", s.deviceDetails)
	mux.HandleFunc("DELETE /v1/sessions", s.revokeAllSessions)
	mux.HandleFunc("GET /v1/profile", s.profile)
	mux.HandleFunc("PATCH /v1/profile", s.updateProfile)
	mux.HandleFunc("GET /v1/users/search", s.searchUsers)
	mux.HandleFunc("POST /v1/friends/requests", s.sendFriendRequest)
	mux.HandleFunc("GET /v1/friends/requests", s.listFriendRequests)
	mux.HandleFunc("POST /v1/friends/requests/{id}/accept", s.acceptFriendRequest)
	mux.HandleFunc("DELETE /v1/friends/requests/{id}", s.rejectFriendRequest)
	mux.HandleFunc("GET /v1/friends", s.listFriends)
	mux.HandleFunc("DELETE /v1/friends/{id}", s.removeFriend)
	mux.HandleFunc("POST /v1/blocks/{id}", s.blockUser)
	mux.HandleFunc("GET /v1/blocks", s.listBlocks)
	mux.HandleFunc("POST /v1/messages", s.sendMessage)
	mux.HandleFunc("GET /v1/messages/unread", s.unreadMessages)
	mux.HandleFunc("GET /v1/messages/conversations/{id}", s.messageHistory)
	mux.HandleFunc("POST /v1/messages/{id}/read", s.readMessage)
	mux.HandleFunc("POST /v1/trophies/{game}/sync", s.syncTrophies)
	mux.HandleFunc("GET /v1/trophies/{game}", s.listTrophies)
	mux.HandleFunc("GET /v1/realtime", s.realtime)
	mux.HandleFunc("GET /v1/presence/{id}", s.presence)
	mux.HandleFunc("DELETE /v1/blocks/{id}", s.unblockUser)
	return s.requestMetrics.observe(logger, requestLimit(limitRequests(mux))), nil
}

func requestLimit(next http.Handler) http.Handler {
	ordinary := http.MaxBytesHandler(next, 1<<20)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/admin/store/packages" {
			// The upload handler authenticates before reading and caps the stream.
			next.ServeHTTP(w, r)
			return
		}
		ordinary.ServeHTTP(w, r)
	})
}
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
	if !registrationOnlineIDValid(request.OnlineID) || len(request.Password) < 12 || len(request.Password) > 128 || emailErr != nil || address.Address != request.Email || len(request.Email) > 254 || request.DisplayName == "" || len(request.DisplayName) > 64 {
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
	if err := s.createAccount(r.Context(), id, request, hash, compat.NativeName{}); err != nil {
		if database.IsUniqueViolation(err) {
			writeError(w, http.StatusConflict, "email or online ID already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "could not create account")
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
	id, hash, ok := s.verifyLogin(w, r, request.Email, request.Password)
	if !ok {
		return
	}
	credentials, err := (sessions.Store{Pool: s.db, AccessTTL: s.cfg.SessionTTL}).Create(r.Context(), id, request.ClientID, hash)
	if errors.Is(err, sessions.ErrInvalid) {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	writeJSON(w, http.StatusOK, credentials)
}

func (s *server) verifyLogin(w http.ResponseWriter, r *http.Request, email, password string) (string, string, bool) {
	if len(email) > 254 || len(password) > 128 {
		writeError(w, http.StatusBadRequest, "invalid login fields")
		return "", "", false
	}
	id, hash, err := s.checkAccountPassword(r.Context(), email, password)
	if errors.Is(err, errPasswordBusy) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "authentication busy")
		return "", "", false
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return "", "", false
	}
	return id.AccountID, hash, true
}

var errPasswordBusy = errors.New("authentication busy")

func (s *server) checkAccountPassword(ctx context.Context, email, password string) (compat.TicketIdentity, string, error) {
	var id compat.TicketIdentity
	if len(email) > 254 || len(password) > 128 {
		return id, "", compat.ErrNativeCredentials
	}
	select {
	case s.passwordSlots <- struct{}{}:
	default:
		return id, "", errPasswordBusy
	}
	defer s.releasePasswordSlot()
	var hash, status string
	err := s.db.QueryRow(ctx, `SELECT id, password_hash, status, online_id, account_epoch FROM users WHERE email_normalized=$1`, email).
		Scan(&id.AccountID, &hash, &status, &id.OnlineID, &id.Epoch)
	if err != nil {
		hash = s.dummyHash
	}
	valid := auth.VerifyPassword(password, hash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return compat.TicketIdentity{}, "", err
	}
	if err != nil || !valid || status != "active" {
		return compat.TicketIdentity{}, "", compat.ErrNativeCredentials
	}
	return id, hash, nil
}

func (s *server) nativeAuthenticate(ctx context.Context, email, password string) (compat.TicketIdentity, error) {
	id, _, err := s.checkAccountPassword(ctx, strings.ToLower(strings.TrimSpace(email)), password)
	return id, err
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticate(r); !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	result, err := s.db.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL AND oauth_client_id IS NULL`, auth.TokenHash(bearer(r)))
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
func (s *server) updateProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	var request profileUpdateRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	request.DisplayName = strings.TrimSpace(request.DisplayName)
	if request.DisplayName == "" || len(request.DisplayName) > 64 || len(request.Description) > 500 || (request.Privacy != "public" && request.Privacy != "friends" && request.Privacy != "private") {
		writeError(w, 400, "invalid profile fields")
		return
	}
	_, err := s.db.Exec(r.Context(), `WITH updated AS (UPDATE users SET display_name=$1 WHERE id=$2 RETURNING id) UPDATE profiles SET description=$3, privacy=$4, updated_at=now() WHERE user_id IN (SELECT id FROM updated)`, request.DisplayName, id, request.Description, request.Privacy)
	if err != nil {
		writeError(w, 500, "could not update profile")
		return
	}
	s.profile(w, r)
}
func (s *server) searchUsers(w http.ResponseWriter, r *http.Request) {
	viewer, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) < 1 || len(query) > 16 {
		writeError(w, 400, "invalid search query")
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT u.id, u.online_id, u.display_name, u.created_at FROM users u JOIN profiles p ON p.user_id=u.id WHERE starts_with(u.online_id_normalized,$1) AND u.status='active' AND (u.id=$2 OR p.privacy='public' OR (p.privacy='friends' AND EXISTS (SELECT 1 FROM friendships WHERE user_id=$2 AND friend_id=u.id))) AND NOT EXISTS (SELECT 1 FROM blocked_users WHERE (blocker_id=$2 AND blocked_id=u.id) OR (blocked_id=$2 AND blocker_id=u.id)) ORDER BY u.online_id_normalized LIMIT 25`, strings.ToLower(query), viewer)
	if err != nil {
		writeError(w, 500, "search failed")
		return
	}
	defer rows.Close()
	users := make([]map[string]any, 0)
	for rows.Next() {
		var id, onlineID, displayName string
		var created time.Time
		if err := rows.Scan(&id, &onlineID, &displayName, &created); err != nil {
			writeError(w, 500, "search failed")
			return
		}
		users = append(users, map[string]any{"id": id, "online_id": onlineID, "display_name": displayName, "created_at": created})
	}
	if err := rows.Err(); err != nil {
		writeError(w, 500, "search failed")
		return
	}
	writeJSON(w, 200, map[string]any{"users": users})
}
func (s *server) sendFriendRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	var request friendRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	request.OnlineID = strings.TrimSpace(request.OnlineID)
	var target string
	err := s.db.QueryRow(r.Context(), `SELECT id FROM users WHERE online_id_normalized=$1 AND status='active'`, strings.ToLower(request.OnlineID)).Scan(&target)
	if err != nil {
		writeError(w, 404, "user not found")
		return
	}
	if target == id {
		writeError(w, 400, "cannot add yourself")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "could not create request")
		return
	}
	defer tx.Rollback(context.Background())
	if err := lockSocialPair(r.Context(), tx, id, target); err != nil {
		writeError(w, 500, "could not lock relationship")
		return
	}
	var blocked bool
	if err = tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM blocked_users WHERE (blocker_id=$1 AND blocked_id=$2) OR (blocker_id=$2 AND blocked_id=$1))`, id, target).Scan(&blocked); err != nil || blocked {
		writeError(w, 403, "friend request not allowed")
		return
	}
	var already bool
	if err = tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM friendships WHERE (user_id=$1 AND friend_id=$2) OR (user_id=$2 AND friend_id=$1))`, id, target).Scan(&already); err != nil || already {
		writeError(w, 409, "users are already friends")
		return
	}
	requestID, err := auth.NewID()
	if err != nil {
		writeError(w, 500, "could not create request")
		return
	}
	result, err := tx.Exec(r.Context(), `INSERT INTO friend_requests(id,sender_id,recipient_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, requestID, id, target)
	if err != nil {
		writeError(w, 500, "could not create request")
		return
	}
	if result.RowsAffected() != 1 {
		writeError(w, 409, "request already exists")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "could not commit request")
		return
	}
	s.notify(target, "friend.requested", requestID)
	s.nativeSocialChanged(id, target)
	writeJSON(w, 201, map[string]string{"id": requestID})
}
func (s *server) listFriendRequests(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	direction := r.URL.Query().Get("direction")
	if direction == "" {
		direction = "incoming"
	}
	if direction != "incoming" && direction != "outgoing" {
		writeError(w, 400, "invalid direction")
		return
	}
	cursor, ok := socialCursor(w, r)
	if !ok {
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT f.id,u.online_id,u.display_name,f.created_at FROM friend_requests f JOIN users u ON u.id=CASE WHEN $2='incoming' THEN f.sender_id ELSE f.recipient_id END WHERE (CASE WHEN $2='incoming' THEN f.recipient_id ELSE f.sender_id END)=$1 AND f.id>$3 ORDER BY f.id LIMIT 100`, id, direction, cursor)
	if err != nil {
		writeError(w, 500, "could not list requests")
		return
	}
	defer rows.Close()
	result := make([]map[string]any, 0)
	for rows.Next() {
		var requestID, onlineID, name string
		var created time.Time
		if err := rows.Scan(&requestID, &onlineID, &name, &created); err != nil {
			writeError(w, 500, "could not list requests")
			return
		}
		result = append(result, map[string]any{"id": requestID, "online_id": onlineID, "display_name": name, "created_at": created})
	}
	if err := rows.Err(); err != nil {
		writeError(w, 500, "could not list requests")
		return
	}
	writeJSON(w, 200, map[string]any{"requests": result})
}
func (s *server) acceptFriendRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	requestID := r.PathValue("id")
	if !validUserID(requestID) {
		writeError(w, 400, "invalid request ID")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "could not accept request")
		return
	}
	defer tx.Rollback(context.Background())
	var sender string
	if err := tx.QueryRow(r.Context(), `SELECT sender_id FROM friend_requests WHERE id=$1 AND recipient_id=$2`, requestID, id).Scan(&sender); err != nil {
		writeError(w, 404, "request not found")
		return
	}
	if err := lockSocialPair(r.Context(), tx, id, sender); err != nil {
		writeError(w, 500, "could not lock relationship")
		return
	}
	var allowed bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM friend_requests WHERE id=$1 AND recipient_id=$2) AND NOT EXISTS(SELECT 1 FROM blocked_users WHERE (blocker_id=$2 AND blocked_id=$3) OR (blocker_id=$3 AND blocked_id=$2))`, requestID, id, sender).Scan(&allowed); err != nil {
		writeError(w, 500, "could not check relationship")
		return
	}
	if !allowed {
		writeError(w, 409, "request no longer available")
		return
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO friendships(user_id,friend_id) VALUES($1,$2),($2,$1) ON CONFLICT DO NOTHING`, id, sender); err != nil {
		writeError(w, 500, "could not accept request")
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM friend_requests WHERE id=$1`, requestID); err != nil {
		writeError(w, 500, "could not accept request")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "could not accept request")
		return
	}
	s.notify(sender, "friend.accepted", id)
	s.nativeSocialChanged(id, sender)
	w.WriteHeader(204)
}
func (s *server) rejectFriendRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	requestID := r.PathValue("id")
	if !validUserID(requestID) {
		writeError(w, 400, "invalid request ID")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "could not remove request")
		return
	}
	defer tx.Rollback(context.Background())
	var sender, recipient string
	if err := tx.QueryRow(r.Context(), `SELECT sender_id,recipient_id FROM friend_requests WHERE id=$1 AND (sender_id=$2 OR recipient_id=$2)`, requestID, id).Scan(&sender, &recipient); err != nil {
		writeError(w, 404, "request not found")
		return
	}
	if err := lockSocialPair(r.Context(), tx, sender, recipient); err != nil {
		writeError(w, 500, "could not lock relationship")
		return
	}
	result, err := tx.Exec(r.Context(), `DELETE FROM friend_requests WHERE id=$1`, requestID)
	if err != nil {
		writeError(w, 500, "could not remove request")
		return
	}
	if result.RowsAffected() != 1 {
		writeError(w, 404, "request not found")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "could not commit removal")
		return
	}
	s.nativeSocialChanged(sender, recipient)
	w.WriteHeader(204)
}
func (s *server) listFriends(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	cursor, ok := socialCursor(w, r)
	if !ok {
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT u.id,u.online_id,u.display_name FROM friendships f JOIN users u ON u.id=f.friend_id WHERE f.user_id=$1 AND u.status='active' AND u.id>$2 ORDER BY u.id LIMIT 100`, id, cursor)
	if err != nil {
		writeError(w, 500, "could not list friends")
		return
	}
	defer rows.Close()
	result := make([]map[string]string, 0)
	for rows.Next() {
		var uid, onlineID, name string
		if err := rows.Scan(&uid, &onlineID, &name); err != nil {
			writeError(w, 500, "could not list friends")
			return
		}
		result = append(result, map[string]string{"id": uid, "online_id": onlineID, "display_name": name})
	}
	if err := rows.Err(); err != nil {
		writeError(w, 500, "could not list friends")
		return
	}
	writeJSON(w, 200, map[string]any{"friends": result})
}
func (s *server) removeFriend(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	target := r.PathValue("id")
	if !validUserID(target) {
		writeError(w, 400, "invalid user ID")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "could not remove friendship")
		return
	}
	defer tx.Rollback(context.Background())
	if err := lockSocialPair(r.Context(), tx, id, target); err != nil {
		writeError(w, 500, "could not lock relationship")
		return
	}
	result, err := tx.Exec(r.Context(), `DELETE FROM friendships WHERE (user_id=$1 AND friend_id=$2) OR (user_id=$2 AND friend_id=$1)`, id, target)
	if err != nil {
		writeError(w, 500, "could not remove friendship")
		return
	}
	if result.RowsAffected() == 0 {
		writeError(w, 404, "friendship not found")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "could not commit removal")
		return
	}
	s.nativeSocialChanged(id, target)
	w.WriteHeader(204)
}
func (s *server) blockUser(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	target := r.PathValue("id")
	if !validUserID(target) || target == id {
		writeError(w, 400, "invalid block target")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "could not block user")
		return
	}
	defer tx.Rollback(context.Background())
	if err := lockSocialPair(r.Context(), tx, id, target); err != nil {
		writeError(w, 500, "could not lock relationship")
		return
	}
	if err := blockSocialPair(r.Context(), tx, id, target); err != nil {
		writeError(w, 500, "could not block user")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "could not commit block")
		return
	}
	s.nativeSocialChanged(id, target)
	w.WriteHeader(204)
}
func (s *server) unblockUser(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, 401, "invalid session")
		return
	}
	result, err := s.db.Exec(r.Context(), `DELETE FROM blocked_users WHERE blocker_id=$1 AND blocked_id=$2`, id, r.PathValue("id"))
	if err != nil || result.RowsAffected() != 1 {
		writeError(w, 404, "block not found")
		return
	}
	w.WriteHeader(204)
}
func (s *server) authenticate(r *http.Request) (string, bool) {
	token := bearer(r)
	if token == "" {
		return "", false
	}
	var id string
	err := s.db.QueryRow(r.Context(), `SELECT s.user_id FROM sessions s JOIN users u ON u.id=s.user_id
LEFT JOIN oauth_clients c ON c.client_id=s.oauth_client_id
WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>now() AND u.status='active'
AND (s.oauth_client_id IS NULL OR ($2<>'' AND $2=ANY(s.oauth_scopes) AND $2=ANY(c.allowed_scopes)))`, auth.TokenHash(token), oauthScopeForRequest(r)).Scan(&id)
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
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body exceeds limit")
			return false
		}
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
