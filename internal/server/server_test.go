package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/PSN-Reborn/PSNserver/internal/realtime"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestAccountSessionLifecycle(t *testing.T) {
	databaseURL := os.Getenv("PSN_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("PSN_DATABASE_URL required")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	handler, err := New(ctx, pool, config.Config{SessionTTL: 15 * time.Minute, DeviceVerificationURI: "https://example.test/device"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	registered := request("POST", "/v1/auth/register", "", account, 201)
	t.Run("native sign-in and profile", func(t *testing.T) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "ticket.pem")
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
			t.Fatal(err)
		}
		native, err := New(ctx, pool, config.Config{NativeTicketKeyPath: path}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		post := func(route, contentType, body string, secure bool) *httptest.ResponseRecorder {
			scheme := "http"
			if secure {
				scheme = "https"
			}
			req := httptest.NewRequest(http.MethodPost, scheme+"://example.test"+route, strings.NewReader(body))
			req.Header.Set("Content-Type", contentType)
			result := httptest.NewRecorder()
			native.ServeHTTP(result, req)
			return result
		}
		const formType = "application/x-www-form-urlencoded"
		bind := post("/native/reg/bindAccount.action", formType, url.Values{"username": {email}, "password": {account["password"]}}.Encode(), true)
		if bind.Code != 200 || bind.Body.Len() != 100 || !bytes.Contains(bind.Body.Bytes(), []byte(onlineID)) {
			t.Fatalf("unexpected binding response: %d, %d bytes", bind.Code, bind.Body.Len())
		}
		cam := post("/native/cam/authenticate.action", formType, url.Values{"username": {email}, "password": {account["password"]}}.Encode(), true)
		if cam.Code != 200 || cam.Body.Len() != 222 || !bytes.HasPrefix(cam.Body.Bytes(), bind.Body.Bytes()) {
			t.Fatalf("unexpected native account-management response: %d, %d bytes", cam.Code, cam.Body.Len())
		}
		form := url.Values{"type": {"0"}, "serviceid": {"IV0001-NPXS01001_00"}, "consoleid": {strings.Repeat("0", 64)}, "loginid": {email}, "password": {account["password"]}}
		if result := post("/nav/auth", formType, form.Encode(), false); result.Code != 403 {
			t.Fatalf("plain HTTP sign-in: %d", result.Code)
		}
		form.Set("loginid", "\x01"+email)
		form.Set("password", "wrong")
		if result := post("/nav/auth", formType, form.Encode(), true); result.Header().Get("X-I-5-Status") != "NG; reason=14" || result.Body.Len() != 0 {
			t.Fatalf("wrong-password response: %d %v", result.Code, result.Header())
		}
		form.Set("password", account["password"])
		ticket := post("/nav/auth", formType, form.Encode(), true)
		if ticket.Code != 200 || ticket.Header().Get("X-I-5-Status") != "OK" {
			t.Fatalf("native sign-in: %d %v", ticket.Code, ticket.Header())
		}
		form.Set("loginid", email[:1]+"\x01"+email[1:])
		if result := post("/nav/auth", formType, form.Encode(), true); result.Header().Get("X-I-5-Status") != "NG; reason=14" || result.Body.Len() != 0 {
			t.Fatalf("embedded control byte response: %d %v", result.Code, result.Header())
		}
		signer, err := compat.LoadNativeTicketSigner(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Run("XMPP bind and roster", func(t *testing.T) {
			s := &server{db: pool, shutdown: ctx, hub: realtime.NewHub()}
			client, peer := net.Pipe()
			defer client.Close()
			go s.serveNativeXMPP(peer, signer)
			if err := client.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(client)
			exchange := func(input, suffix string) string {
				t.Helper()
				if input != "" {
					if _, err := io.WriteString(client, input); err != nil {
						t.Fatal(err)
					}
				}
				var output strings.Builder
				for !strings.HasSuffix(output.String(), suffix) {
					ch, err := reader.ReadByte()
					if err != nil {
						t.Fatalf("reading XMPP response %q: %v", output.String(), err)
					}
					output.WriteByte(ch)
				}
				return output.String()
			}
			const start = `<stream:stream xmlns="jabber:client" xmlns:stream="http://etherx.jabber.org/streams">`
			if got := exchange(start, `</stream:features>`); !strings.Contains(got, "I5R-TICKET-AUTH") {
				t.Fatal(got)
			}
			if got := exchange(`<auth xmlns="`+xmppSASL+`" mechanism="I5R-TICKET-AUTH">`+base64.StdEncoding.EncodeToString(ticket.Body.Bytes())+`</auth>`, `/>`); !strings.HasPrefix(got, "<success ") {
				t.Fatal(got)
			}
			exchange(start, `</stream:features>`)
			if got := exchange(`<iq type="set" id="bind"><bind xmlns="`+xmppBind+`"><resource>ps3</resource></bind></iq>`, `</iq>`); !strings.Contains(got, onlineID+"@us.np.np.playstation.net/ps3") {
				t.Fatal(got)
			}
			if got := exchange(`<iq type="get" id="friends"><query xmlns="`+xmppRoster+`"/></iq>`, `</iq>`); !strings.Contains(got, `<query xmlns="jabber:iq:roster"></query>`) {
				t.Fatal(got)
			}
			friendName := "F" + id[:8]
			friend := request("POST", "/v1/auth/register", "", map[string]string{
				"online_id": friendName, "email": "friend-" + email, "password": account["password"], "display_name": "Native Friend",
			}, 201)
			address := friendName + "@us.np.np.playstation.net"
			if _, err := io.WriteString(client, `<presence type="subscribe" to="`+address+`"/>`); err != nil {
				t.Fatal(err)
			}
			exchange(`<iq type="get" id="sync"><ping xmlns="urn:xmpp:ping"/></iq>`, `</iq>`)
			var requestID string
			if err := pool.QueryRow(ctx, `SELECT id FROM friend_requests WHERE sender_id=$1 AND recipient_id=$2`, registered["id"], friend["id"]).Scan(&requestID); err != nil {
				t.Fatal(err)
			}
			if err := s.mutateNativeFriend(compat.TicketIdentity{AccountID: friend["id"].(string), OnlineID: friendName, Epoch: 0}, onlineID+"@us.np.np.playstation.net", "subscribed"); err != nil {
				t.Fatal(err)
			}
			if got := exchange(`<iq type="get" id="friends"><query xmlns="`+xmppRoster+`"/></iq>`, `</iq>`); !strings.Contains(got, address) {
				t.Fatal(got)
			}
			incomingID, err := auth.NewID()
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.storeMessage(ctx, friend["id"].(string), registered["id"].(string), incomingID, "Hello from a friend", nil); err != nil {
				t.Fatal(err)
			}
			fetch := `<iq type="get" id="stored"><fetch xmlns="` + xmppStored + `"/></iq>`
			exchange(fetch, `</iq>`)
			if got := exchange("", `</message>`); !strings.Contains(got, "Hello from a friend") || !strings.Contains(got, `delay="1"`) {
				t.Fatal(got)
			}
			exchange(fetch, `</iq>`)
			if got := exchange(`<iq type="get" id="sync"><ping xmlns="urn:xmpp:ping"/></iq>`, `</iq>`); strings.Contains(got, "Hello from a friend") {
				t.Fatal("message delivered twice")
			}
			stanza := `<message type="chat" id="out" to="` + address + `"><body>Reply</body></message>`
			exchange(stanza+stanza+`<iq type="get" id="sync"><ping xmlns="urn:xmpp:ping"/></iq>`, `</iq>`)
			var count int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE sender_id=$1 AND recipient_id=$2 AND body='Reply'`, registered["id"], friend["id"]).Scan(&count); err != nil || count != 1 {
				t.Fatalf("native message deduplication: count=%d err=%v", count, err)
			}
			exchange(`<presence type="unsubscribe" to="`+address+`"/><iq type="get" id="friends"><query xmlns="`+xmppRoster+`"/></iq>`, `</iq>`)
			if _, err := pool.Exec(ctx, `DELETE FROM messages WHERE (sender_id=$1 AND recipient_id=$2) OR (sender_id=$2 AND recipient_id=$1)`, registered["id"], friend["id"]); err != nil {
				t.Fatal(err)
			}
		})
		readProfile := func(raw []byte) *httptest.ResponseRecorder {
			return post("/basic_view/sec/get_self_profile", "text/xml", "<profile><ticket>"+base64.StdEncoding.EncodeToString(raw)+"</ticket></profile>", true)
		}
		if result := readProfile(ticket.Body.Bytes()); result.Code != 200 || !strings.Contains(result.Body.String(), "<onlinename>Test User</onlinename>") {
			t.Fatalf("native self profile: %d %s", result.Code, result.Body.String())
		}
		padded := make([]byte, 635)
		copy(padded, ticket.Body.Bytes())
		if result := readProfile(padded); result.Code != 200 {
			t.Fatalf("zero-padded profile ticket rejected: %d", result.Code)
		}
		padded[len(padded)-1] = 1
		if result := readProfile(padded); result.Code != 200 || !strings.Contains(result.Body.String(), "<onlinename>Test User</onlinename>") {
			t.Fatalf("native self profile with trailing buffer bytes: %d %s", result.Code, result.Body.String())
		}
		padded[ticket.Body.Len()-1] ^= 1
		if result := readProfile(padded); result.Code != 401 {
			t.Fatalf("modified ticket in profile buffer accepted: %d", result.Code)
		}
		forged := bytes.Clone(ticket.Body.Bytes())
		forged[len(forged)-1] ^= 1
		if result := readProfile(forged); result.Code != 401 {
			t.Fatalf("modified ticket accepted: %d", result.Code)
		}
		const nativeGame = "NPWR98765_00"
		if _, err := pool.Exec(ctx, `INSERT INTO trophy_games(id,title) VALUES($1,'Native test game') ON CONFLICT DO NOTHING`, nativeGame); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO trophy_definitions(game_id,trophy_id,title,grade) VALUES($1,0,'Native test trophy','bronze') ON CONFLICT DO NOTHING`, nativeGame); err != nil {
			t.Fatal(err)
		}
		syncTrophy := func(entries string) *httptest.ResponseRecorder {
			body := `<nptrophy><ticket>` + base64.StdEncoding.EncodeToString(ticket.Body.Bytes()) + `</ticket><list><info npcommid="` + nativeGame + `"><trophies>` + entries + `</trophies></info></list></nptrophy>`
			return post("/trophy/sec/sync_trophies", "text/xml", body, true)
		}
		const unlock = `<trophy id="1" type="0">2025-01-01T00:00:00Z</trophy>`
		if result := syncTrophy(unlock + `<trophy id="2" type="0">2025-01-01T00:00:00Z</trophy>`); result.Code != 404 {
			t.Fatalf("unknown trophy response: %d %s", result.Code, result.Body.String())
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM trophy_unlocks WHERE game_id=$1 AND user_id=$2`, nativeGame, registered["id"]).Scan(&count); err != nil || count != 0 {
			t.Fatalf("native trophy sync failed to roll back: count=%d err=%v", count, err)
		}
		if result := syncTrophy(unlock); result.Code != 200 || !strings.Contains(result.Body.String(), unlock) {
			t.Fatalf("native trophy sync: %d %s", result.Code, result.Body.String())
		}
		summary := post("/trophy/sec/get_multi_user_info_privacy", "text/xml", "<nptrophy><ticket>"+base64.StdEncoding.EncodeToString(ticket.Body.Bytes())+"</ticket></nptrophy>", true)
		if summary.Code != 200 || !strings.Contains(summary.Body.String(), "<point>15</point>") {
			t.Fatalf("native trophy summary: %d %s", summary.Code, summary.Body.String())
		}
		if _, err := pool.Exec(ctx, `UPDATE users SET account_epoch=account_epoch+1 WHERE id=$1`, registered["id"]); err != nil {
			t.Fatal(err)
		}
		if result := readProfile(ticket.Body.Bytes()); result.Code != 401 {
			t.Fatalf("revoked ticket accepted: %d", result.Code)
		}
	})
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
	for _, path := range []string{"/healthz", "/readyz", "/v1/status"} {
		request("GET", path, "", nil, 200)
	}
	metrics, err := api.Client().Get(api.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	metricsBody, err := io.ReadAll(metrics.Body)
	metrics.Body.Close()
	if err != nil || metrics.StatusCode != 200 || !bytes.Contains(metricsBody, []byte("psn_http_requests_total")) {
		t.Fatalf("metrics response: %d, %v", metrics.StatusCode, err)
	}
	request("POST", "/v1/auth/email/resend", token, nil, 503)
	request("POST", "/v1/auth/recovery/request", "", map[string]string{"email": email}, 503)
	clientID := "test-" + id
	redirect := "http://127.0.0.1:32123/return"
	if _, err := pool.Exec(ctx, `INSERT INTO oauth_clients(client_id,name,redirect_uris,allowed_scopes,public_client) VALUES($1,'Test Client',$2,$3,true)`, clientID, []string{redirect}, []string{"profile"}); err != nil {
		t.Fatal(err)
	}
	verifier := strings.Repeat("a", 43)
	hash := sha256.Sum256([]byte(verifier))
	approval, err := json.Marshal(map[string]any{
		"client_id": clientID, "redirect_uri": redirect, "response_type": "code", "scope": "profile", "state": "example-state",
		"code_challenge": base64.RawURLEncoding.EncodeToString(hash[:]), "code_challenge_method": "S256", "approve": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	authorize, err := http.NewRequest("POST", api.URL+"/v1/oauth/authorize", bytes.NewReader(approval))
	if err != nil {
		t.Fatal(err)
	}
	authorize.Header.Set("Content-Type", "application/json")
	authorize.Header.Set("Authorization", "Bearer "+token)
	oauthHTTP := *api.Client()
	oauthHTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	authorized, err := oauthHTTP.Do(authorize)
	if err != nil {
		t.Fatal(err)
	}
	authorized.Body.Close()
	location, err := authorized.Location()
	if err != nil || authorized.StatusCode != 303 || location.Query().Get("state") != "example-state" || location.Query().Get("code") == "" {
		t.Fatalf("OAuth authorization failed: %d, %v", authorized.StatusCode, err)
	}
	getQuery := url.Values{
		"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"scope": {"profile"}, "state": {"get-state"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])},
		"code_challenge_method": {"S256"},
	}
	getAuthorized, err := oauthHTTP.Get(api.URL + "/v1/oauth/authorize?" + getQuery.Encode())
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(getAuthorized.Body)
	getAuthorized.Body.Close()
	if err != nil || getAuthorized.StatusCode != 200 || getAuthorized.Header.Get("Location") != "" || !bytes.Contains(page, []byte("Authorize Test Client")) {
		t.Fatalf("OAuth consent page failed: %d, %v", getAuthorized.StatusCode, err)
	}
	getQuery.Set("approve", "true")
	request("GET", "/v1/oauth/authorize?"+getQuery.Encode(), token, nil, 400)
	getQuery.Set("email", email)
	getQuery.Set("password", "strong test password")
	for _, origin := range []string{"https://example.test", api.URL} {
		form, err := http.NewRequest("POST", api.URL+"/v1/oauth/authorize", strings.NewReader(getQuery.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		form.Header.Set("Origin", origin)
		form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		result, err := oauthHTTP.Do(form)
		if err != nil {
			t.Fatal(err)
		}
		result.Body.Close()
		if origin != api.URL {
			if result.StatusCode != 403 || result.Header.Get("Location") != "" {
				t.Fatal("cross-origin consent was accepted")
			}
			continue
		}
		callback, err := result.Location()
		if err != nil || result.StatusCode != 303 || callback.Query().Get("state") != "get-state" || callback.Query().Get("code") == "" {
			t.Fatalf("browser consent failed: %d, %v", result.StatusCode, err)
		}
		location = callback
	}
	oauthPost := func(path string, form url.Values, want int) map[string]any {
		t.Helper()
		form.Set("client_id", clientID)
		response, err := oauthHTTP.PostForm(api.URL+path, form)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != want {
			body, _ := io.ReadAll(response.Body)
			t.Fatalf("%s: status %d, want %d: %s", path, response.StatusCode, want, body)
		}
		var result map[string]any
		if path != "/v1/oauth/revoke" {
			if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	exchange := url.Values{"grant_type": {"authorization_code"}, "redirect_uri": {redirect}, "code": {location.Query().Get("code")}, "code_verifier": {strings.Repeat("b", 43)}}
	if oauthPost("/v1/oauth/token", exchange, 400)["error"] != "invalid_grant" {
		t.Fatal("wrong PKCE verifier accepted")
	}
	exchange.Set("code_verifier", verifier)
	grant := oauthPost("/v1/oauth/token", exchange, 200)
	if grant["scope"] != "profile" || oauthPost("/v1/oauth/token", exchange, 400)["error"] != "invalid_grant" {
		t.Fatal("OAuth scopes or code replay incorrect")
	}
	access := grant["access_token"].(string)
	request("GET", "/v1/profile", access, nil, 200)
	request("GET", "/v1/friends", access, nil, 401)
	request("GET", "/v1/friends/requests", access, nil, 401)
	request("GET", "/v1/messages/unread", access, nil, 401)
	request("GET", "/v1/trophies/TEST-GAME", access, nil, 401)
	request("PATCH", "/v1/profile", access, map[string]string{"privacy": "public"}, 401)
	request("DELETE", "/v1/sessions", access, nil, 401)
	request("GET", "/v1/realtime", access, nil, 401)
	request("POST", "/v1/oauth/authorize", access, nil, 401)
	refresh := grant["refresh_token"].(string)
	request("POST", "/v1/auth/refresh", "", map[string]string{"refresh_token": refresh}, 401)
	rotation := oauthPost("/v1/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, 200)
	newAccess := rotation["access_token"].(string)
	request("GET", "/v1/profile", newAccess, nil, 200)
	if _, err := pool.Exec(ctx, `UPDATE oauth_clients SET allowed_scopes=ARRAY['friends'] WHERE client_id=$1`, clientID); err != nil {
		t.Fatal(err)
	}
	request("GET", "/v1/profile", newAccess, nil, 401)
	request("GET", "/v1/friends", newAccess, nil, 401)
	if got := oauthPost("/v1/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rotation["refresh_token"].(string)}}, 400)["error"]; got != "invalid_grant" {
		t.Fatalf("refresh accepted removed scope: %v", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE oauth_clients SET allowed_scopes=ARRAY['profile'] WHERE client_id=$1`, clientID); err != nil {
		t.Fatal(err)
	}
	oauthPost("/v1/oauth/revoke", url.Values{"token": {rotation["refresh_token"].(string)}}, 200)
	request("GET", "/v1/profile", newAccess, nil, 401)
	for _, outcome := range []string{"approved", "denied", "expired"} {
		device := oauthPost("/v1/oauth/device/authorize", url.Values{"scope": {"profile"}}, 200)
		code := device["device_code"].(string)
		userCode := device["user_code"].(string)
		poll := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {code}}
		setPollReady := func() {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE oauth_device_grants SET poll_after=now()-interval '1 second' WHERE device_hash=$1`, auth.TokenHash(code)); err != nil {
				t.Fatal(err)
			}
		}
		if outcome == "expired" {
			if _, err := pool.Exec(ctx, `UPDATE oauth_device_grants SET expires_at=now()-interval '1 second' WHERE device_hash=$1`, auth.TokenHash(code)); err != nil {
				t.Fatal(err)
			}
			if got := oauthPost("/v1/oauth/token", poll, 400)["error"]; got != "expired_token" {
				t.Fatalf("expired device grant: %v", got)
			}
			continue
		}
		if got := oauthPost("/v1/oauth/token", poll, 400)["error"]; got != "slow_down" {
			t.Fatalf("early device poll: %v", got)
		}
		setPollReady()
		if got := oauthPost("/v1/oauth/token", poll, 400)["error"]; got != "authorization_pending" {
			t.Fatalf("pending device grant: %v", got)
		}
		request("GET", "/v1/oauth/device/consent?user_code="+url.QueryEscape(userCode), token, nil, 200)
		decision := map[string]any{"user_code": userCode, "client_id": clientID, "approve": outcome == "approved"}
		request("POST", "/v1/oauth/device/consent", access, decision, 401)
		request("POST", "/v1/oauth/device/consent", token, decision, 204)
		setPollReady()
		if outcome == "denied" {
			if got := oauthPost("/v1/oauth/token", poll, 400)["error"]; got != "access_denied" {
				t.Fatalf("denied device grant: %v", got)
			}
			continue
		}
		deviceGrant := oauthPost("/v1/oauth/token", poll, 200)
		request("GET", "/v1/profile", deviceGrant["access_token"].(string), nil, 200)
		if got := oauthPost("/v1/oauth/token", poll, 400)["error"]; got != "invalid_grant" {
			t.Fatalf("device replay: %v", got)
		}
	}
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
	peerID := otherAccount["id"].(string)
	if blocks := request("GET", "/v1/blocks", token, nil, 200)["blocks"].([]any); len(blocks) != 1 {
		t.Fatalf("expected one block, got %d", len(blocks))
	}
	request("DELETE", "/v1/blocks/"+peerID, token, nil, 204)
	request("DELETE", "/v1/blocks/"+peerID, token, nil, 404)
	for _, accept := range []bool{false, true} {
		pending := request("POST", "/v1/friends/requests", otherToken, map[string]string{"online_id": onlineID}, 201)
		path := "/v1/friends/requests/" + pending["id"].(string)
		if !accept {
			request("DELETE", path, otherToken, nil, 204)
			continue
		}
		request("POST", path+"/accept", token, nil, 204)
		request("DELETE", "/v1/friends/"+peerID, token, nil, 204)
	}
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
	beforeRecovery := request("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": "replacement password"}, 200)
	issueEmailToken := func(purpose string) map[string]string {
		t.Helper()
		secret, err := auth.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO account_email_tokens(user_id,purpose,token_hash,expires_at)
SELECT id,$2,$3,now()+interval '1 minute' FROM users WHERE email_normalized=$1`, email, purpose, auth.TokenHash(secret)); err != nil {
			t.Fatal(err)
		}
		return map[string]string{"token": secret}
	}
	verify := issueEmailToken("verify")
	request("POST", "/v1/auth/email/verify", "", verify, 204)
	request("POST", "/v1/auth/email/verify", "", verify, 400)
	reset := issueEmailToken("reset")
	reset["new_password"] = "recovered password"
	request("POST", "/v1/auth/recovery/complete", "", reset, 204)
	request("GET", "/v1/profile", beforeRecovery["access_token"].(string), nil, 401)
	request("POST", "/v1/auth/recovery/complete", "", reset, 400)
	adminLogin := request("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": "recovered password"}, 200)
	adminToken := adminLogin["access_token"].(string)
	moderationPath := "/v1/admin/users/" + otherAccount["id"].(string) + "/status"
	decision := map[string]string{"status": "suspended", "reason": "integration test"}
	request("PATCH", moderationPath, adminToken, decision, 403)
	if _, err := pool.Exec(ctx, `UPDATE users SET administrator=true WHERE email_normalized=$1`, email); err != nil {
		t.Fatal(err)
	}
	targetLogin := request("POST", "/v1/auth/login", "", map[string]string{"email": otherEmail, "password": "strong test password"}, 200)
	request("PATCH", moderationPath, adminToken, decision, 204)
	request("PATCH", moderationPath, adminToken, decision, 204)
	request("GET", "/v1/profile", targetLogin["access_token"].(string), nil, 401)
	request("POST", "/v1/auth/login", "", map[string]string{"email": otherEmail, "password": "strong test password"}, 401)
	decision["status"] = "active"
	request("PATCH", moderationPath, adminToken, decision, 204)
	request("GET", "/v1/profile", targetLogin["access_token"].(string), nil, 401)
	var audited int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM moderation_actions WHERE target_id=$1`, otherAccount["id"]).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("expected two audited status changes, got %d: %v", audited, err)
	}
	clientPath := "/v1/admin/oauth/clients/managed-" + id
	clientConfig := map[string]any{"name": "Managed Client", "public": false, "redirect_uris": []string{redirect}, "scopes": []string{"profile"}}
	managed := request("PUT", clientPath, adminToken, clientConfig, 201)
	if secret, ok := managed["client_secret"].(string); !ok || len(secret) != 43 {
		t.Fatal("confidential client did not receive a generated secret")
	}
	request("PUT", clientPath, adminToken, clientConfig, 409)
	request("DELETE", clientPath, adminToken, nil, 204)
}
