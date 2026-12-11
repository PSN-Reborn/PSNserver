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
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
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
	handler, err := New(pool, config.Config{SessionTTL: 15 * time.Minute}, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	request("POST", "/v1/auth/logout", token, nil, 204)
	request("GET", "/v1/profile", token, nil, 401)
}
