package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestAccountSessionLifecycle(t *testing.T) {
	url := os.Getenv("PSN_DATABASE_URL")
	if url == "" {
		t.Fatal("PSN_DATABASE_URL required")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	handler, err := New(ctx, pool, config.Config{SessionTTL: 15 * time.Minute}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(handler)
	defer api.Close()
	id, err := auth.NewID()
	if err != nil {
		t.Fatal(err)
	}
	onlineID := "T" + id[:8]
	email := id + "@example.test"
	request := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, api.URL+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := api.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d", method, path, response.StatusCode, want)
		}
		var result map[string]any
		if want != 204 {
			if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	account := map[string]string{"online_id": onlineID, "email": email, "password": "strong test password", "display_name": "Test User"}
	request("POST", "/v1/auth/register", "", account, 201)
	request("POST", "/v1/auth/register", "", account, 409)
	request("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": "wrong"}, 401)
	login := request("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": "strong test password"}, 200)
	token, ok := login["access_token"].(string)
	if !ok || token == "" {
		t.Fatal("missing access token")
	}
	profile := request("GET", "/v1/profile", token, nil, 200)
	if profile["online_id"] != onlineID {
		t.Fatal("profile not persisted")
	}
	if _, exists := profile["email"]; exists {
		t.Fatal("email leaked")
	}
	request("GET", "/v1/profile", "", nil, 401)
	otherID, err := auth.NewID()
	if err != nil {
		t.Fatal(err)
	}
	otherOnlineID := "T" + otherID[:8]
	otherEmail := otherID + "@example.test"
	otherAccount := request("POST", "/v1/auth/register", "", map[string]string{"online_id": otherOnlineID, "email": otherEmail, "password": "strong test password", "display_name": "Second User"}, 201)
	otherLogin := request("POST", "/v1/auth/login", "", map[string]string{"email": otherEmail, "password": "strong test password"}, 200)
	otherToken := otherLogin["access_token"].(string)
	game := "TEST-" + strings.ToUpper(id[:8])
	if _, err := pool.Exec(ctx, `INSERT INTO trophy_games(id,title) VALUES($1,'Integration Game')`, game); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO trophy_definitions(game_id,trophy_id,title,grade) VALUES($1,0,'First','bronze'),($1,1,'Second','silver')`, game); err != nil {
		t.Fatal(err)
	}
	trophyPath := "/v1/trophies/" + game
	unlockedAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	unlock := func(ids ...int) map[string]any {
		items := make([]map[string]any, 0, len(ids))
		for _, trophyID := range ids {
			items = append(items, map[string]any{"trophy_id": trophyID, "unlocked_at": unlockedAt})
		}
		return map[string]any{"unlocks": items}
	}
	request("POST", trophyPath+"/sync", "", unlock(0), 401)
	request("POST", trophyPath+"/sync", token, unlock(0, 900), 404)
	firstSync := request("POST", trophyPath+"/sync", token, unlock(0), 200)
	if firstSync["inserted"] != float64(1) {
		t.Fatal("failed batch did not roll back or unlock was not stored")
	}
	retrySync := request("POST", trophyPath+"/sync", token, unlock(0), 200)
	if retrySync["existing"] != float64(1) {
		t.Fatal("trophy retry duplicated unlock")
	}
	for _, account := range []struct {
		token string
		count float64
	}{{token, 1}, {otherToken, 0}} {
		summary := request("GET", trophyPath, account.token, nil, 200)
		if summary["total"] != float64(2) || summary["unlocked"] != account.count || len(summary["trophies"].([]any)) != 2 {
			t.Fatalf("unexpected trophy summary: %v", summary)
		}
	}
	friendRequest := request("POST", "/v1/friends/requests", token, map[string]string{"online_id": otherOnlineID}, 201)
	request("POST", "/v1/friends/requests", token, map[string]string{"online_id": otherOnlineID}, 409)
	request("POST", "/v1/friends/requests", otherToken, map[string]string{"online_id": onlineID}, 409)
	requestPath := "/v1/friends/requests/" + friendRequest["id"].(string)
	request("POST", requestPath+"/accept", token, nil, 404)
	requests := request("GET", "/v1/friends/requests", otherToken, nil, 200)["requests"].([]any)
	if len(requests) != 1 {
		t.Fatal("incoming request missing")
	}
	request("POST", requestPath+"/accept", otherToken, nil, 204)
	wsCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	socket, _, err := websocket.Dial(wsCtx, api.URL+"/v1/realtime", &websocket.DialOptions{
		Subprotocols: []string{realtimeProtocol},
		HTTPHeader:   http.Header{"Authorization": {"Bearer " + otherToken}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	var event struct {
		Version int    `json:"version"`
		Type    string `json:"type"`
		Data    struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := wsjson.Read(wsCtx, socket, &event); err != nil || event.Type != "ready" || event.Version != 1 {
		t.Fatalf("unexpected ready event: %+v, %v", event, err)
	}
	presencePath := "/v1/presence/" + otherAccount["id"].(string)
	if request("GET", presencePath, token, nil, 200)["online"] != true {
		t.Fatal("connected friend is offline")
	}
	messageKey, err := auth.NewID()
	if err != nil {
		t.Fatal(err)
	}
	messageBody := map[string]string{"recipient_id": otherAccount["id"].(string), "client_message_id": messageKey, "body": "Persistent offline message"}
	stored := request("POST", "/v1/messages", token, messageBody, 201)
	if err := wsjson.Read(wsCtx, socket, &event); err != nil || event.Type != "message.received" || event.Data.ID != stored["id"] {
		t.Fatalf("unexpected message event: %+v, %v", event, err)
	}
	if err := socket.Close(websocket.StatusNormalClosure, "test disconnect"); err != nil {
		t.Fatal(err)
	}
	retried := request("POST", "/v1/messages", token, messageBody, 200)
	if stored["id"] != retried["id"] {
		t.Fatal("message retry duplicated storage")
	}
	messageBody["body"] = "changed content"
	request("POST", "/v1/messages", token, messageBody, 409)
	messageBody["body"] = "Persistent offline message"
	unread := request("GET", "/v1/messages/unread", otherToken, nil, 200)
	if unread["count"] != float64(1) {
		t.Fatal("unread count incorrect")
	}
	readPath := "/v1/messages/" + stored["id"].(string) + "/read"
	request("POST", readPath, token, nil, 404)
	request("POST", readPath, otherToken, nil, 204)
	unread = request("GET", "/v1/messages/unread", otherToken, nil, 200)
	if unread["count"] != float64(0) {
		t.Fatal("read state not stored")
	}
	history := request("GET", "/v1/messages/conversations/"+otherAccount["id"].(string), token, nil, 200)["messages"].([]any)
	if len(history) != 1 {
		t.Fatal("message history incorrect")
	}
	for _, session := range []string{token, otherToken} {
		friends := request("GET", "/v1/friends", session, nil, 200)["friends"].([]any)
		if len(friends) != 1 {
			t.Fatal("friendship is not symmetric")
		}
	}
	request("PATCH", "/v1/profile", otherToken, map[string]string{"display_name": "Private User", "description": "private bio", "privacy": "private"}, 200)
	search := request("GET", "/v1/users/search?q="+otherOnlineID, token, nil, 200)["users"].([]any)
	if len(search) != 0 {
		t.Fatal("private profile appeared in search")
	}
	request("POST", "/v1/blocks/"+otherAccount["id"].(string), token, nil, 204)
	request("POST", "/v1/messages", token, messageBody, 403)
	for _, session := range []string{token, otherToken} {
		friends := request("GET", "/v1/friends", session, nil, 200)["friends"].([]any)
		if len(friends) != 0 {
			t.Fatal("block did not remove friendship")
		}
	}
	request("POST", "/v1/friends/requests", otherToken, map[string]string{"online_id": onlineID}, 403)
	request("POST", "/v1/auth/logout", token, nil, 204)
	request("GET", "/v1/profile", token, nil, 401)
	request("POST", "/v1/auth/refresh", "", map[string]string{"refresh_token": login["refresh_token"].(string)}, 401)
	rotated := request("POST", "/v1/auth/refresh", "", map[string]string{"refresh_token": otherLogin["refresh_token"].(string)}, 200)
	request("GET", "/v1/profile", otherToken, nil, 401)
	request("GET", "/v1/profile", rotated["access_token"].(string), nil, 200)
	request("POST", "/v1/auth/refresh", "", map[string]string{"refresh_token": otherLogin["refresh_token"].(string)}, 401)
	request("GET", "/v1/profile", rotated["access_token"].(string), nil, 401)
	newLogin := request("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": "strong test password"}, 200)
	newToken := newLogin["access_token"].(string)
	request("POST", "/v1/auth/password", newToken, map[string]string{"current_password": "incorrect", "new_password": "replacement password"}, 401)
	request("POST", "/v1/auth/password", newToken, map[string]string{"current_password": "strong test password", "new_password": "replacement password"}, 204)
	request("GET", "/v1/profile", newToken, nil, 401)
	request("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": "strong test password"}, 401)
	request("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": "replacement password"}, 200)
}
