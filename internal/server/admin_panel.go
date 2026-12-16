package server

import (
	"embed"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
)

//go:embed adminui/*
var adminAssets embed.FS

func (s *server) registerAdminPanel(mux *http.ServeMux) {
	for path, file := range map[string]string{"/admin": "index.html", "/admin/panel.js": "panel.js", "/admin/panel.css": "panel.css", "/admin/ps-plus.svg": "ps-plus.svg"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' https://static-resource.np.community.playstation.net; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			http.ServeFileFS(w, r, adminAssets, "adminui/"+file)
		})
	}
	mux.HandleFunc("GET /v1/admin/panel/{section}", s.adminPanelData)
	mux.HandleFunc("GET /v1/admin/metrics", s.adminMetrics)
	mux.HandleFunc("GET /v1/admin/operations", s.adminOperations)
	mux.HandleFunc("POST /v1/admin/score/delete", s.adminDeleteScore)
	mux.HandleFunc("GET /v1/admin/score/entries", s.adminScoreEntries)
	mux.HandleFunc("GET /v1/admin/game-registry", s.adminReadGameRegistry)
	mux.HandleFunc("PUT /v1/admin/game-registry", s.adminWriteGameRegistry)
	mux.HandleFunc("GET /v1/admin/service-probes", s.adminServiceProbes)
	mux.HandleFunc("GET /v1/admin/leaderboards", s.adminLeaderboards)
	mux.HandleFunc("GET /v1/admin/rooms", s.adminGameRooms)
	mux.HandleFunc("PATCH /v1/admin/games/{id}/maintenance", s.adminGameMaintenance)
	mux.HandleFunc("POST /v1/admin/users/{id}/revoke-sessions", s.adminRevokeSessions)
	mux.HandleFunc("PATCH /v1/admin/users/{id}/plus-badge", s.adminPlusBadge)
	mux.HandleFunc("PATCH /v1/admin/reports/{id}", s.adminReviewReport)
	mux.HandleFunc("POST /v1/admin/news", s.adminSaveNews)
	mux.HandleFunc("PUT /v1/admin/news/{id}", s.adminSaveNews)
	mux.HandleFunc("POST /v1/admin/store/packages", s.adminUploadStorePackage)
	mux.HandleFunc("PATCH /v1/admin/store/packages/{id}", s.adminPublishStorePackage)
	mux.HandleFunc("GET /v1/store/catalog", s.storeCatalog)
	mux.HandleFunc("GET /v1/store/packages/{id}", s.storePackageDownload)
}

func (s *server) panelAdmin(w http.ResponseWriter, r *http.Request) (string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return "", false
	}
	var allowed bool
	err := s.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1 AND administrator AND status='active')`, actor).Scan(&allowed)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "administration unavailable")
		return "", false
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "administrator privileges required")
		return "", false
	}
	return actor, true
}

func (s *server) adminPanelData(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	const pageSize = 50
	page := 0
	if value := r.URL.Query().Get("page"); value != "" {
		var err error
		page, err = strconv.Atoi(value)
		if err != nil || page < 0 || page > 10000 {
			writeError(w, http.StatusBadRequest, "invalid page")
			return
		}
	}
	var query string
	args := []any{pageSize + 1, page * pageSize}
	switch r.PathValue("section") {
	case "overview":
		query = `SELECT json_build_object('accounts', (SELECT count(*) FROM users),
			'active_accounts', (SELECT count(*) FROM users WHERE status='active'),
			'pending_reports', (SELECT count(*) FROM native_message_reports WHERE reviewed_at IS NULL),
			'oauth_clients', (SELECT count(*) FROM oauth_clients))`
		args = nil
	case "users":
		search := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(search) > 100 {
			writeError(w, http.StatusBadRequest, "search too long")
			return
		}
		query = `SELECT row_to_json(item) FROM (
			SELECT u.id, u.online_id, u.display_name, u.status, u.suspended_until, u.administrator, u.created_at,
			       p.native_avatar_id, p.last_online_at, coalesce(p.plus_badge, false) AS plus_badge
			FROM users u LEFT JOIN profiles p ON p.user_id=u.id
			WHERE $3='' OR strpos(u.online_id_normalized, lower($3)) > 0 OR strpos(lower(u.display_name), lower($3)) > 0 OR u.id::text=$3
			ORDER BY u.online_id_normalized, u.id LIMIT $1 OFFSET $2) item`
		args = append(args, search)
	case "reports":
		query = `SELECT row_to_json(item) FROM (
			SELECT r.message_id::text AS message_id, sender.id AS sender_id, sender.online_id AS sender,
			recipient.online_id AS reporter, m.body, r.reason, r.created_at, r.decision, r.reviewed_at,
			reviewer.online_id AS reviewer, r.review_note
			FROM native_message_reports r JOIN messages m ON m.id=r.message_id
			JOIN users sender ON sender.id=m.sender_id JOIN users recipient ON recipient.id=m.recipient_id
			LEFT JOIN users reviewer ON reviewer.id=r.reviewer_id
			ORDER BY (r.reviewed_at IS NULL) DESC, r.created_at DESC, r.message_id DESC LIMIT $1 OFFSET $2) item`
	case "audit":
		target := r.URL.Query().Get("target")
		if target != "" && !validUserID(target) {
			writeError(w, 400, "invalid audit target")
			return
		}
		query = `SELECT row_to_json(item) FROM (
			SELECT coalesce(actor.online_id,'system') AS actor, target.online_id AS target, a.action, a.reason, a.created_at
			FROM admin_audit a LEFT JOIN users actor ON actor.id=a.actor_id LEFT JOIN users target ON target.id=a.target_id
			WHERE $3='' OR a.target_id::text=$3
			ORDER BY a.created_at DESC, a.id DESC LIMIT $1 OFFSET $2) item`
		args = append(args, target)
	case "sessions":
		query = `SELECT row_to_json(item) FROM (
			SELECT u.online_id, s.client_id, s.created_at, s.last_activity_at, s.expires_at
			FROM sessions s JOIN users u ON u.id=s.user_id
			WHERE s.revoked_at IS NULL AND s.expires_at>now() AND u.status='active'
			ORDER BY s.last_activity_at DESC,s.id LIMIT $1 OFFSET $2) item`
	case "oauth":
		query = `SELECT row_to_json(item) FROM (
			SELECT client_id, name, redirect_uris, allowed_scopes, public_client FROM oauth_clients
			ORDER BY client_id LIMIT $1 OFFSET $2) item`
	case "news":
		query = `SELECT row_to_json(item) FROM (
			SELECT n.id,n.title,n.body,n.published_at,n.updated_at,u.online_id AS editor
			FROM whats_new_news n JOIN users u ON u.id=n.updated_by
			ORDER BY n.updated_at DESC,n.id DESC LIMIT $1 OFFSET $2) item`
	case "store":
		query = `SELECT row_to_json(item) FROM (
			SELECT content_id,title,description,category,byte_size,sha256,published_at
			FROM store_packages ORDER BY updated_at DESC,content_id LIMIT $1 OFFSET $2) item`
	default:
		http.NotFound(w, r)
		return
	}
	rows, err := s.db.Query(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "administration unavailable")
		return
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0, pageSize+1)
	for rows.Next() {
		var item json.RawMessage
		if err := rows.Scan(&item); err != nil {
			writeError(w, http.StatusServiceUnavailable, "administration unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, http.StatusServiceUnavailable, "administration unavailable")
		return
	}
	more := len(items) > pageSize
	if more {
		items = items[:pageSize]
	}
	if r.PathValue("section") == "users" {
		for i, item := range items {
			item, err := s.adminPlayerCard(item)
			if err != nil {
				writeError(w, http.StatusServiceUnavailable, "administration unavailable")
				return
			}
			items[i] = item
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "has_more": more})
}

func (s *server) adminPlayerCard(item json.RawMessage) (json.RawMessage, error) {
	var player struct {
		ID             string     `json:"id"`
		OnlineID       string     `json:"online_id"`
		DisplayName    string     `json:"display_name"`
		Status         string     `json:"status"`
		SuspendedUntil *time.Time `json:"suspended_until"`
		Administrator  bool       `json:"administrator"`
		CreatedAt      time.Time  `json:"created_at"`
		LastOnlineAt   *time.Time `json:"last_online_at"`
		AvatarID       *int32     `json:"native_avatar_id,omitempty"`
		AvatarURL      string     `json:"avatar_url,omitempty"`
		Online         bool       `json:"online"`
		Game           string     `json:"game,omitempty"`
		PlusBadge      bool       `json:"plus_badge"`
	}
	if err := json.Unmarshal(item, &player); err != nil {
		return nil, err
	}
	if player.AvatarID != nil {
		player.AvatarURL = nativeStockAvatarURL(*player.AvatarID)
	}
	if player.AvatarURL == "" && s.cfg.NativeAvatarPath != "" {
		player.AvatarURL = nativeDefaultAvatarPath
	}
	// XMB can bind an authenticated PSN connection before advertising availability to Friends.
	player.Online = player.Status == "active" && (s.hub.Online(player.ID) || s.nativeRooms.connected(player.ID))
	if player.Online {
		game := s.nativeGames.get(player.ID)
		player.Game = game.LocalName
		if player.Game == "" {
			player.Game = game.DefaultName
		}
	}
	return json.Marshal(player)
}

func (s *server) adminPlusBadge(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	var request struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	target := r.PathValue("id")
	if !validUserID(target) || request.Enabled == nil {
		writeError(w, http.StatusBadRequest, "invalid Plus badge update")
		return
	}
	result, err := s.db.Exec(r.Context(), `WITH administrator AS MATERIALIZED (
		SELECT id FROM users WHERE id=$1 AND administrator AND status='active' FOR UPDATE
	), authorized AS MATERIALIZED (
		SELECT s.user_id FROM sessions s JOIN administrator a ON a.id=s.user_id
		WHERE s.token_hash=$2 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp() FOR UPDATE OF s
	), changed AS (
		UPDATE profiles SET plus_badge=$4, updated_at=now() WHERE user_id=$3 AND EXISTS (SELECT 1 FROM authorized) RETURNING user_id
	) INSERT INTO admin_audit(actor_id,target_id,action,reason)
	SELECT $1,user_id,'profile.plus',CASE WHEN $4 THEN 'Plus enabled' ELSE 'Plus disabled' END FROM changed`,
		actor, auth.TokenHash(bearer(r)), target, *request.Enabled)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not save Plus badge")
		return
	}
	if result.RowsAffected() == 0 {
		writeError(w, http.StatusConflict, "profile is missing or administrator session expired")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminReviewReport(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	var request struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	messageID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	request.Note = strings.TrimSpace(request.Note)
	if err != nil || messageID < 1 || len(request.Note) == 0 || len(request.Note) > 500 ||
		(request.Decision != "dismissed" && request.Decision != "actioned") {
		writeError(w, http.StatusBadRequest, "invalid review")
		return
	}
	result, err := s.db.Exec(r.Context(), `WITH administrator AS MATERIALIZED (
		SELECT id FROM users WHERE id=$2 AND administrator AND status='active' FOR UPDATE
	), authorized AS MATERIALIZED (
		SELECT s.user_id FROM sessions s JOIN administrator a ON a.id=s.user_id
		WHERE s.token_hash=$3 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp() FOR UPDATE OF s
	), changed AS (
	UPDATE native_message_reports r SET reviewed_at=now(), reviewer_id=a.user_id, decision=$4, review_note=$5
	FROM authorized a WHERE r.message_id=$1 AND r.reviewed_at IS NULL RETURNING r.message_id
	) INSERT INTO admin_audit(actor_id,action,reason)
	SELECT $2,'report.review','Message '||message_id::text||': '||$4||' / '||$5 FROM changed`,
		messageID, actor, auth.TokenHash(bearer(r)), request.Decision, request.Note)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not save review")
		return
	}
	if result.RowsAffected() == 0 {
		writeError(w, http.StatusConflict, "report is missing, already reviewed, or session expired")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
