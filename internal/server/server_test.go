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
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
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
		avatarPath := filepath.Join(t.TempDir(), "avatar.png")
		var avatarPNG bytes.Buffer
		if err := png.Encode(&avatarPNG, image.NewRGBA(image.Rect(0, 0, 128, 128))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(avatarPath, avatarPNG.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		native, err := New(ctx, pool, config.Config{NativeTicketKeyPath: path, NativeProfileHost: "psn.example.com", NativeAvatarPath: avatarPath}, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
		cam := post("/native/cam/authenticate.action", formType, url.Values{"username": {"\x01" + email}, "password": {account["password"]}}.Encode(), true)
		if cam.Code != 200 || cam.Body.Len() != 222 {
			t.Fatalf("unexpected native account-management response: %d, %d bytes", cam.Code, cam.Body.Len())
		}
		wantCAMBinding := bytes.Clone(bind.Body.Bytes())
		copy(wantCAMBinding[8+0x22:], []byte{0, 0, 0, 1})
		if !bytes.HasPrefix(cam.Body.Bytes(), wantCAMBinding) ||
			!bytes.Equal(cam.Body.Bytes()[100:104], []byte{0, 0x5f, 0, 0x3c}) ||
			!bytes.Equal(cam.Body.Bytes()[104+0x0c:104+0x10], []byte{0, 0, 0, 1}) {
			t.Fatal("unexpected CAM binding or Account Information selector fields")
		}
		cookies := cam.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly {
			t.Fatal("missing secure account management cookie")
		}
		camAction := func(action string, form url.Values, signedIn bool) *httptest.ResponseRecorder {
			req := httptest.NewRequest("POST", "https://example.test/native/cam/"+action+".action", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", formType)
			if signedIn {
				req.AddCookie(cookies[0])
			}
			reply := httptest.NewRecorder()
			native.ServeHTTP(reply, req)
			return reply
		}
		for _, attempt := range []struct {
			password string
			cookie   bool
			status   byte
		}{{account["password"], true, 0}, {"wrong", true, 0x14}, {account["password"], false, 0x14}} {
			got := camAction("verifyAccountPass", url.Values{"password": {attempt.password}}, attempt.cookie)
			if got.Code != 200 || !bytes.Equal(got.Body.Bytes(), []byte{0, attempt.status, 0, 0}) {
				t.Fatalf("unexpected CAM password verification: %d %x", got.Code, got.Body.Bytes())
			}
		}
		for _, step := range []struct {
			action string
			form   url.Values
			cookie bool
			want   []byte
		}{
			{"getOptIn", nil, true, []byte{0, 0, 0, 0, 0, 0x68, 0, 8, 0, 0, 0, 1, 0, 0, 0, 1}},
			{"setOptIn", url.Values{"scexOptinFlag": {"true"}}, false, []byte{0, 0x14, 0, 0}},
			{"setOptIn", url.Values{"scexOptinFlag": {"true"}, "affiliatesOptinFlag": {"true"}}, true, make([]byte, 4)},
			{"setOptIn", url.Values{"scexOptinFlag": {"false"}}, true, make([]byte, 4)},
			{"setOptIn", url.Values{"affiliatesOptinFlag": {"false", "true"}}, true, []byte{0, 0x46, 0, 0}},
			{"getOptIn", nil, true, []byte{0, 0, 0, 0, 0, 0x68, 0, 8, 0, 0, 0, 1, 0, 0, 0, 2}},
		} {
			if got := camAction(step.action, step.form, step.cookie); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), step.want) {
				t.Fatalf("unexpected CAM %s response: %d %x", step.action, got.Code, got.Body.Bytes())
			}
		}
		nameReply := make([]byte, 8+0x46)
		copy(nameReply[4:], []byte{0, 0x67, 0, 0x4e})
		nameReply = append(nameReply, 0, 0x65, 0, 0, 0, 0x66, 0, 0)
		if got := camAction("getName", nil, true); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), nameReply) {
			t.Fatalf("unexpected CAM name for existing account: %d %x", got.Code, got.Body.Bytes())
		}
		name := url.Values{"account.firstName": {"CAM"}, "account.lastName": {"Test"}}
		if got := camAction("setName", name, false); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), []byte{0, 0x14, 0, 0}) {
			t.Fatalf("unauthenticated CAM name update: %d %x", got.Code, got.Body.Bytes())
		}
		if got := camAction("setName", name, true); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), make([]byte, 4)) {
			t.Fatalf("CAM name update: %d %x", got.Code, got.Body.Bytes())
		}
		copy(nameReply[8+4:], "CAM")
		copy(nameReply[8+0x25:], "Test")
		if got := camAction("getName", nil, true); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), nameReply) {
			t.Fatalf("CAM name readback: %d %x", got.Code, got.Body.Bytes())
		}
		address := url.Values{
			"address.1": {"123 Test St"}, "address.2": {"Unit 5"},
			"address.city": {"Test City"}, "address.province": {"CA"}, "address.postalCode": {"90001"},
		}
		if got := camAction("getProv", nil, true); got.Code != 200 || !bytes.Contains(got.Body.Bytes(), []byte("California\x00")) {
			t.Fatalf("CAM province catalog: %d, %d bytes", got.Code, got.Body.Len())
		}
		const emptyAddress = "\x00\x00\x00\x00\x00\x4f\x00\x00\x00\x50\x00\x00\x00\x51\x00\x00\x00\x52\x00\x00\x00\x36\x00\x00\x00\x54\x00\x00"
		const savedAddress = "\x00\x00\x00\x00\x00\x4f\x00\x0c123 Test St\x00\x00\x50\x00\x07Unit 5\x00\x00\x51\x00\x00" +
			"\x00\x52\x00\x0aTest City\x00\x00\x36\x00\x03CA\x00\x00\x54\x00\x0690001\x00"
		for _, step := range []struct {
			action string
			form   url.Values
			cookie bool
			want   string
		}{
			{"getResAddr", nil, true, emptyAddress},
			{"setResAddr", address, false, "\x00\x14\x00\x00"},
			{"setResAddr", url.Values{"address.1": {"duplicate", "fields"}}, true, "\x00\x46\x00\x00"},
			{"setResAddr", address, true, "\x00\x00\x00\x00"},
			{"getResAddr", nil, true, savedAddress},
		} {
			if got := camAction(step.action, step.form, step.cookie); got.Code != 200 || got.Body.String() != step.want {
				t.Fatalf("unexpected CAM %s response: %d %x", step.action, got.Code, got.Body.Bytes())
			}
		}
		camAction("delSess", nil, true)
		if got := camAction("verifyAccountPass", url.Values{"password": {account["password"]}}, true); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), []byte{0, 0x14, 0, 0}) {
			t.Fatalf("closed CAM session reused: %d %x", got.Code, got.Body.Bytes())
		}
		if got := camAction("getResAddr", nil, true); got.Code != 200 || got.Body.String() != "\x00\x14\x00\x00" {
			t.Fatalf("address read with closed CAM session: %d %x", got.Code, got.Body.Bytes())
		}
		reopen := httptest.NewRequest("POST", "https://example.test/native/cam/authenticate.action",
			strings.NewReader(url.Values{"username": {email}, "password": {account["password"]}}.Encode()))
		reopen.Header.Set("Content-Type", formType)
		// Use another client address so this extra sign-in does not consume the NAV test's rate-limit budget.
		reopen.RemoteAddr = "192.0.2.2:1234"
		cam = httptest.NewRecorder()
		native.ServeHTTP(cam, reopen)
		cookies = cam.Result().Cookies()
		if cam.Code != 200 || len(cookies) != 1 {
			t.Fatalf("CAM reauthentication: %d, %d cookies", cam.Code, len(cookies))
		}
		if got := camAction("getResAddr", nil, true); got.Code != 200 || got.Body.String() != savedAddress {
			t.Fatalf("CAM address readback after reauthentication: %d %x", got.Code, got.Body.Bytes())
		}
		camAction("delSess", nil, true)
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
			s := &server{db: pool, shutdown: ctx, hub: realtime.NewHub(), nativeEvents: realtime.NewHub(), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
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
			if got := exchange(`<iq type="set" id="add"><query xmlns="`+xmppRoster+`"><item jid="`+address+`"/></query></iq>`, `</iq>`); !strings.Contains(got, `type="result" id="add"`) {
				t.Fatal(got)
			}
			pendingItem := `<item jid="` + address + `" subscription="none" ask="subscribe"/>`
			if got := exchange(`<presence type="subscribe" to="`+address+`"/>`, `</iq>`); !strings.Contains(got, pendingItem) || !strings.Contains(got, `type="set"`) {
				t.Fatal(got)
			}
			if got := exchange(`<iq type="get" id="pending"><query xmlns="`+xmppRoster+`"/></iq>`, `</iq>`); !strings.Contains(got, pendingItem) {
				t.Fatal(got)
			}
			var requestID string
			if err := pool.QueryRow(ctx, `SELECT id FROM friend_requests WHERE sender_id=$1 AND recipient_id=$2`, registered["id"], friend["id"]).Scan(&requestID); err != nil {
				t.Fatal(err)
			}
			friendIdentity := compat.TicketIdentity{AccountID: friend["id"].(string), OnlineID: friendName, Epoch: 0}
			expiredIdentity := friendIdentity
			expiredIdentity.Expires = time.Now().Add(-time.Minute).UnixMilli()
			if !s.nativeXMPPAccountActive(expiredIdentity) {
				t.Fatal("bound stream revalidation rejected an active account after ticket expiry")
			}
			expiredIdentity.Epoch++
			if s.nativeXMPPAccountActive(expiredIdentity) {
				t.Fatal("bound stream revalidation accepted a mismatched account epoch")
			}
			ownerAddress := onlineID + "@us.np.np.playstation.net"
			incoming, err := s.nativeRosterEntries(friendIdentity)
			if err != nil || len(incoming) != 1 || nativeRosterItem(incoming[0].Name, incoming[0].Subscription) != `<item jid="`+ownerAddress+`" subscription="none" asked="subscribe"/>` {
				t.Fatalf("incoming roster: %v, %v", incoming, err)
			}
			if err := s.mutateNativeFriend(friendIdentity, ownerAddress, "subscribe"); err != nil {
				t.Fatal(err)
			}
			if err := s.mutateNativeFriend(friendIdentity, ownerAddress, "subscribed"); err != nil {
				t.Fatal(err)
			}
			var pending int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM friend_requests WHERE (sender_id=$1 AND recipient_id=$2) OR (sender_id=$2 AND recipient_id=$1)`, registered["id"], friend["id"]).Scan(&pending); err != nil || pending != 0 {
				t.Fatalf("pending requests after acceptance: count=%d err=%v", pending, err)
			}
			if got := exchange("", `</iq>`); !strings.Contains(got, `type="set"`) || !strings.Contains(got, `jid="`+address+`" subscription="both"`) {
				t.Fatal(got)
			}
			t.Run("text chat room", func(t *testing.T) {
				owner := compat.TicketIdentity{AccountID: registered["id"].(string), OnlineID: onlineID}
				checkNativeRoomExchange(t, s, owner, friendIdentity)
			})
			exchange(`<presence/><iq type="get" id="online"><ping xmlns="urn:xmpp:ping"/></iq>`, `</iq>`)
			friendPresence := s.hub.Connect(friendIdentity.AccountID)
			defer s.hub.Disconnect(friendPresence)
			s.nativePresenceChanged(friendIdentity.AccountID, false)
			if got := exchange("", `/>`); !strings.Contains(got, `<presence from="`+address+`/ps3"/>`) {
				t.Fatalf("live online status: %s", got)
			}
			s.hub.Disconnect(friendPresence)
			s.nativePresenceChanged(friendIdentity.AccountID, true)
			var lastOnline time.Time
			if err := pool.QueryRow(ctx, `SELECT last_online_at FROM profiles WHERE user_id=$1`, friendIdentity.AccountID).Scan(&lastOnline); err != nil {
				t.Fatal(err)
			}
			if got := exchange("", `</presence>`); !strings.Contains(got, `type="unavailable"`) || !strings.Contains(got, `<x xmlns="jabber:x:delay" stamp="`+lastOnline.UTC().Format(time.RFC3339)+`"/>`) {
				t.Fatalf("live offline status: %s", got)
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
			if got := exchange("", `</message>`); !strings.Contains(got, "<body>Hello from a friend</body>") || !strings.Contains(got, `delay="1"`) || strings.Contains(got, ` type=`) {
				t.Fatal(got)
			}
			var storedID int64
			if err := pool.QueryRow(ctx, `SELECT id FROM messages WHERE sender_id=$1 AND client_message_id=$2`, friendIdentity.AccountID, incomingID).Scan(&storedID); err != nil {
				t.Fatal(err)
			}
			const reportRoute = "/report/sec/send_griefreport"
			reportXML := func(encodedTicket string, messageID int64) string {
				return fmt.Sprintf(`<npgrief><ticket>%s</ticket><report category="IM"><messageid>%d</messageid><reason>1</reason><body>Forged body</body></report></npgrief>`, encodedTicket, messageID)
			}
			validReport := reportXML(base64.StdEncoding.EncodeToString(ticket.Body.Bytes()), storedID)
			for _, denied := range []struct {
				body   string
				tls    bool
				status int
			}{
				{validReport, false, http.StatusForbidden},
				{reportXML("bad-ticket", storedID), true, http.StatusUnauthorized},
				{reportXML(base64.StdEncoding.EncodeToString(ticket.Body.Bytes()), storedID+1), true, http.StatusNotFound},
			} {
				if got := post(reportRoute, "text/xml", denied.body, denied.tls); got.Code != denied.status {
					t.Fatalf("report rejection: got %d, want %d", got.Code, denied.status)
				}
			}
			for range 2 {
				if got := post(reportRoute, "text/xml", validReport, true); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `<npgrief><result>00</result></npgrief>`) {
					t.Fatalf("report submission: %d %s", got.Code, got.Body)
				}
			}
			var reason, messageBody string
			if err := pool.QueryRow(ctx, `SELECT r.reason,m.body FROM native_message_reports r JOIN messages m ON m.id=r.message_id WHERE r.message_id=$1`, storedID).Scan(&reason, &messageBody); err != nil || reason != "1" || messageBody != "Hello from a friend" {
				t.Fatalf("stored report: reason=%q message=%q err=%v", reason, messageBody, err)
			}
			var confirmed bool
			confirmation := `SELECT EXISTS (SELECT 1 FROM native_message_delivery WHERE message_id=$1 AND confirmed)`
			if err := pool.QueryRow(ctx, confirmation, storedID).Scan(&confirmed); err != nil || confirmed {
				t.Fatalf("socket write must not confirm delivery: %v, %v", confirmed, err)
			}
			exchange(fmt.Sprintf(`<iq type="set" id="stored-delete"><delete xmlns="%s"><item id="%d"/></delete></iq>`, xmppStored, storedID), `</iq>`)
			if err := pool.QueryRow(ctx, confirmation, storedID).Scan(&confirmed); err != nil || !confirmed {
				t.Fatalf("delete IQ must confirm delivery: %v, %v", confirmed, err)
			}
			exchange(fetch, `</iq>`)
			if got := exchange(`<iq type="get" id="sync"><ping xmlns="urn:xmpp:ping"/></iq>`, `</iq>`); strings.Contains(got, "Hello from a friend") {
				t.Fatal("message delivered twice")
			}
			liveID, err := auth.NewID()
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.storeMessage(ctx, friendIdentity.AccountID, registered["id"].(string), liveID, "Live message", nil); err != nil {
				t.Fatal(err)
			}
			if got := exchange("", `</message>`); !strings.Contains(got, "Live message") {
				t.Fatal(got)
			}
			stanza := `<message type="normal" id="out" to="` + address + `"><body>Reply</body></message>`
			exchange(stanza+stanza+`<iq type="get" id="sync"><ping xmlns="urn:xmpp:ping"/></iq>`, `</iq>`)
			var count int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE sender_id=$1 AND recipient_id=$2 AND body='Reply'`, registered["id"], friend["id"]).Scan(&count); err != nil || count != 1 {
				t.Fatalf("native message deduplication: count=%d err=%v", count, err)
			}
			attachment := base64.StdEncoding.EncodeToString(make([]byte, 56))
			inviteXML := `<message type="normal" id="test-invite" to="` + ownerAddress + `"><x xmlns="http://playstation.net/np/rt/content" context="NPWR05636_00"><data>AQID</data><inline type="application/x-ps3-invitedata">` + attachment + `</inline></x></message>`
			var invite nativeXMPPStanza
			if err := xml.Unmarshal([]byte(inviteXML), &invite); err != nil {
				t.Fatal(err)
			}
			senderConn := &roomTestConn{}
			if !s.nativeXMPPMessage(senderConn, invite, friendIdentity) || !s.nativeXMPPMessage(senderConn, invite, friendIdentity) || senderConn.output.Len() != 0 {
				t.Fatalf("could not submit invitation: %s", senderConn.output.String())
			}
			if got := exchange("", `</message>`); !strings.Contains(got, `<message type="normal"`) || !strings.Contains(got, attachment) || !strings.Contains(got, nativeInviteMIME) {
				t.Fatalf("stored invitation delivery: %s", got)
			}
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE sender_id=$1 AND recipient_id=$2 AND native_invite IS NOT NULL`, friendIdentity.AccountID, registered["id"]).Scan(&count); err != nil || count != 1 {
				t.Fatalf("native invitation deduplication: count=%d err=%v", count, err)
			}
			privacy := func(kind, id, namespace, content string) string {
				t.Helper()
				result := exchange(`<iq type="`+kind+`" id="`+id+`"><query xmlns="`+namespace+`">`+content+`</query></iq>`, `</iq>`)
				if kind == "set" && strings.Contains(result, `type="result"`) {
					if push := exchange("", `</iq>`); !strings.Contains(push, `<iq type="set" id="privacy-`+id+`"><query xmlns="`+namespace+`"><list name="block"/></query></iq>`) {
						t.Fatalf("privacy list push: %s", push)
					}
				}
				return result
			}
			const list = `<list name="block"/>`
			blockItem := func(action string) string {
				return `<list name="block"><item type="jid" action="` + action + `" order="1" value="` + address + `"/></list>`
			}
			if got := privacy("set", "block", xmppSonyPrivacy, blockItem("deny")); !strings.Contains(got, `type="result"`) {
				t.Fatal(got)
			}
			if got := exchange("", `</iq>`); !strings.Contains(got, `jid="`+address+`" subscription="remove"`) {
				t.Fatalf("live roster after block: %s", got)
			}
			if got := privacy("get", "list", xmppPrivacy, list); !strings.Contains(got, address) {
				t.Fatal(got)
			}
			if got := exchange(`<iq type="get" id="friends"><query xmlns="`+xmppRoster+`"/></iq>`, `</iq>`); strings.Contains(got, address) {
				t.Fatal(got)
			}
			if got := exchange(`<presence type="subscribe" to="`+address+`"/>`, `</presence>`); !strings.Contains(got, "not-allowed") {
				t.Fatal(got)
			}
			if got := exchange(`<message type="normal" id="blocked-message" to="`+address+`"><body>Blocked message</body></message>`, `</message>`); !strings.Contains(got, "not-acceptable") {
				t.Fatalf("message to blocked account: %s", got)
			}
			if got := privacy("set", "unblock", xmppSonyPrivacy, blockItem("remove")); !strings.Contains(got, `type="result"`) {
				t.Fatal(got)
			}
			if got := privacy("get", "list", xmppSonyPrivacy, list); !strings.Contains(got, `<list name="block"></list>`) {
				t.Fatal(got)
			}
			if got := privacy("set", "block-again", xmppPrivacy, blockItem("deny")); !strings.Contains(got, `type="result"`) {
				t.Fatal(got)
			}
			const emptyVSHList = `<list name="block"><item action="allow" order="0"/></list>`
			if got := privacy("set", "unblock-last", xmppPrivacy, emptyVSHList); !strings.Contains(got, `type="result"`) {
				t.Fatal(got)
			}
			if got := privacy("get", "list-after-unblock-last", xmppPrivacy, list); !strings.Contains(got, `<list name="block"></list>`) {
				t.Fatal(got)
			}
			if err := s.mutateNativeFriend(friendIdentity, ownerAddress, "subscribe"); err != nil {
				t.Fatal(err)
			}
			// A queued refresh can straddle the commit. Verify both pushes regardless of order.
			first := exchange("", `/>`)
			if strings.Contains(first, `type="subscribe"`) {
				if got := exchange("", `</iq>`); !strings.Contains(got, `asked="subscribe"`) {
					t.Fatalf("live incoming roster: %s", got)
				}
			} else {
				if !strings.Contains(first, `asked="subscribe"`) {
					t.Fatalf("live incoming roster: %s", first)
				}
				exchange("", `</iq>`)
				if got := exchange("", `/>`); !strings.Contains(got, `type="subscribe"`) {
					t.Fatalf("live incoming presence: %s", got)
				}
			}
			if err := s.mutateNativeFriend(friendIdentity, ownerAddress, "unsubscribe"); err != nil {
				t.Fatal(err)
			}
			if got := exchange("", `</iq>`); !strings.Contains(got, `jid="`+address+`" subscription="remove"`) {
				t.Fatalf("live request removal: %s", got)
			}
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
		t.Run("Friends profile and avatar", func(t *testing.T) {
			profile := post("/basic_view/func/get_profile", "text/xml", `<profile><jid>`+onlineID+`@us.np.np.playstation.net</jid></profile>`, true)
			if profile.Code != http.StatusOK || !strings.Contains(profile.Body.String(), "<avatarurl>https://psn.example.com"+nativeDefaultAvatarPath+"</avatarurl>") {
				t.Fatalf("native friend profile: %d %s", profile.Code, profile.Body.String())
			}
			avatar := httptest.NewRecorder()
			native.ServeHTTP(avatar, httptest.NewRequest(http.MethodGet, "https://psn.example.com"+nativeDefaultAvatarPath, nil))
			if avatar.Code != http.StatusOK || avatar.Header().Get("Content-Type") != "image/png" {
				t.Fatalf("native friend avatar: %d %s", avatar.Code, avatar.Header().Get("Content-Type"))
			}
			if !bytes.Equal(avatar.Body.Bytes(), avatarPNG.Bytes()) {
				t.Fatal("native friend avatar changed in transit")
			}
		})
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
		t.Run("Account Information profile update", func(t *testing.T) {
			update := func(raw []byte, fields string) *httptest.ResponseRecorder {
				return post("/basic_update/sec/update_self_profile", "text/xml", "<profile><ticket>"+
					base64.StdEncoding.EncodeToString(raw)+"</ticket>"+fields+"</profile>", true)
			}
			const fields = `<aboutme>XMB test</aboutme><language1>02</language1><language2>3</language2><language3/><avatar size="m"/>`
			if result := update(forged, fields); result.Code != http.StatusUnauthorized {
				t.Fatalf("modified profile update ticket accepted: %d", result.Code)
			}
			if result := update(ticket.Body.Bytes(), fields); result.Code != http.StatusOK {
				t.Fatalf("profile update: %d %s", result.Code, result.Body.String())
			}
			const cardColor = "<ucbgp>00000001ff7000ff</ucbgp>"
			if result := update(ticket.Body.Bytes(), cardColor); result.Code != http.StatusOK {
				t.Fatalf("card color update: %d %s", result.Code, result.Body.String())
			}
			if result := update(ticket.Body.Bytes(), `<ucbgp>invalid</ucbgp>`); result.Code != http.StatusBadRequest {
				t.Fatalf("invalid card color: %d %s", result.Code, result.Body.String())
			}
			const avatar = `<avatar size="l" id="2071"/>`
			if result := update(forged, avatar); result.Code != http.StatusUnauthorized {
				t.Fatalf("modified avatar update ticket accepted: %d", result.Code)
			}
			if result := update(ticket.Body.Bytes(), `<avatar size="l" id="999999"/>`); result.Code != http.StatusBadRequest {
				t.Fatalf("unknown stock avatar: %d %s", result.Code, result.Body.String())
			}
			if result := update(ticket.Body.Bytes(), avatar); result.Code != http.StatusOK {
				t.Fatalf("avatar update: %d %s", result.Code, result.Body.String())
			}
			if result := update(ticket.Body.Bytes(), `<avatar size="l" id="2042"/>`); result.Code != http.StatusBadRequest {
				t.Fatalf("missing stock avatar: %d %s", result.Code, result.Body.String())
			}
			if result := update(ticket.Body.Bytes(), `<language2/>`); result.Code != http.StatusOK {
				t.Fatalf("clear optional language: %d %s", result.Code, result.Body.String())
			}
			result := readProfile(ticket.Body.Bytes())
			const avatarURL = `<avatarurl id="2071">https://static-resource.np.community.playstation.net/avatar_m/WWS_A/A2071_m.png</avatarurl>`
			for _, field := range []string{"<aboutme>XMB test</aboutme>", "<language1>2</language1>", "<language2></language2>", avatarURL, cardColor} {
				if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), field) {
					t.Fatalf("profile readback missing %s: %d %s", field, result.Code, result.Body.String())
				}
			}
			public := post("/basic_view/func/get_profile", "text/xml", "<profile><jid>"+onlineID+"@us.np.np.playstation.net</jid></profile>", true)
			if public.Code != http.StatusOK || !strings.Contains(public.Body.String(), avatarURL) || !strings.Contains(public.Body.String(), cardColor) {
				t.Fatalf("public profile avatar and card color: %d %s", public.Code, public.Body.String())
			}
			if !strings.Contains(public.Body.String(), "<plusicon>0</plusicon>") {
				t.Fatal("Plus badge should be off on existing profiles")
			}
			if _, err := pool.Exec(ctx, `UPDATE profiles SET plus_badge=true WHERE user_id=$1`, registered["id"]); err != nil {
				t.Fatal(err)
			}
			for _, profile := range []*httptest.ResponseRecorder{
				readProfile(ticket.Body.Bytes()),
				post("/basic_view/func/get_profile", "text/xml", "<profile><jid>"+onlineID+"@us.np.np.playstation.net</jid></profile>", true),
				update(ticket.Body.Bytes(), avatar),
			} {
				if profile.Code != http.StatusOK || !strings.Contains(profile.Body.String(), "<plusicon>1</plusicon>") {
					t.Fatalf("enabled Plus badge missing: %d %s", profile.Code, profile.Body.String())
				}
			}
			for _, avatar := range []struct{ id, path string }{
				{"1", "WWS_J/J0001_m.png"},
				{"101", "WWS_A/A0001_m.png"},
				{"201", "WWS_E/E0001_m.png"},
				{"1007", "3RD/30007_m.png"},
				{"2000", "WWS_A/A2000_m.png"},
				{"2117", "WWS_A/A2117_m.png"},
				{"42", "WWS_J/J0042_m.png"},
				{"2030", "WWS_J/J2030_m.png"},
				{"2087", "WWS_J/J2087_m.png"},
				{"2099", "WWS_E/E2099_m.png"},
				{"352", "SCEI/I0052_m.png"},
			} {
				if result := update(ticket.Body.Bytes(), `<avatar size="l" id="`+avatar.id+`"/>`); result.Code != http.StatusOK {
					t.Fatalf("stock avatar %s: %d %s", avatar.id, result.Code, result.Body.String())
				}
				want := `<avatarurl id="` + avatar.id + `">https://static-resource.np.community.playstation.net/avatar_m/` + avatar.path + `</avatarurl>`
				if result := readProfile(ticket.Body.Bytes()); result.Code != http.StatusOK || !strings.Contains(result.Body.String(), want) {
					t.Fatalf("stock avatar %s readback: %d %s", avatar.id, result.Code, result.Body.String())
				}
				if result := post("/basic_view/func/get_profile", "text/xml", "<profile><jid>"+onlineID+"@us.np.np.playstation.net</jid></profile>", true); result.Code != http.StatusOK || !strings.Contains(result.Body.String(), want) {
					t.Fatalf("stock avatar %s public readback: %d %s", avatar.id, result.Code, result.Body.String())
				}
			}
		})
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
		latestBody := `<nptrophy><ticket>` + base64.StdEncoding.EncodeToString(ticket.Body.Bytes()) + `</ticket><max>1</max></nptrophy>`
		latest := post("/trophy/sec/get_latest_trophies_privacy", "text/xml", latestBody, true)
		if latest.Code != http.StatusOK || !strings.Contains(latest.Body.String(), `<trophies><trophy npcommid="`+nativeGame+`" id="1" type="0">2025-01-01T00:00:00Z</trophy></trophies>`) {
			t.Fatalf("native latest trophy: %d %s", latest.Code, latest.Body.String())
		}
		for _, page := range []struct{ start, want string }{
			{"1", `<list><info npcommid="` + nativeGame + `"><last-updated>2025-01-01T00:00:00Z</last-updated><types bronze="1"`},
			{"2", `<list></list>`},
		} {
			body := `<nptrophy><ticket>` + base64.StdEncoding.EncodeToString(ticket.Body.Bytes()) + `</ticket><start>` + page.start + `</start><max>1</max></nptrophy>`
			titles := post("/trophy/sec/get_title_list_privacy", "text/xml", body, true)
			if titles.Code != http.StatusOK || !strings.Contains(titles.Body.String(), page.want) {
				t.Fatalf("native trophy page starting at %s: %d %s", page.start, titles.Code, titles.Body.String())
			}
		}
		detailsBody := `<nptrophy><ticket>` + base64.StdEncoding.EncodeToString(ticket.Body.Bytes()) + `</ticket><list><info npcommid="` + nativeGame + `"><target>00000000000000000000000000000000</target></info></list></nptrophy>`
		details := post("/trophy/sec/get_trophies_privacy", "text/xml", detailsBody, true)
		if details.Code != http.StatusOK || !strings.Contains(details.Body.String(), unlock) || !strings.Contains(details.Body.String(), `bronze="1"`) {
			t.Fatalf("native trophy details: %d %s", details.Code, details.Body.String())
		}
		if _, err := pool.Exec(ctx, `UPDATE users SET account_epoch=account_epoch+1 WHERE id=$1`, registered["id"]); err != nil {
			t.Fatal(err)
		}
		if result := readProfile(ticket.Body.Bytes()); result.Code != 401 {
			t.Fatalf("revoked ticket accepted: %d", result.Code)
		}
		if details := post("/trophy/sec/get_trophies_privacy", "text/xml", detailsBody, true); details.Code != http.StatusUnauthorized {
			t.Fatalf("revoked trophy ticket accepted: %d", details.Code)
		}
		if latest := post("/trophy/sec/get_latest_trophies_privacy", "text/xml", latestBody, true); latest.Code != http.StatusUnauthorized {
			t.Fatalf("revoked latest trophy ticket accepted: %d", latest.Code)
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
	request("GET", "/v1/admin/panel/news", "", nil, 401)
	request("GET", "/v1/admin/panel/news", adminToken, nil, 403)
	request("GET", "/v1/admin/metrics", "", nil, 401)
	request("GET", "/v1/admin/metrics", adminToken, nil, 403)
	request("GET", "/v1/admin/operations", "", nil, 401)
	request("GET", "/v1/admin/operations", adminToken, nil, 403)
	request("GET", "/v1/admin/leaderboards", "", nil, 401)
	request("GET", "/v1/admin/leaderboards", adminToken, nil, 403)
	request("GET", "/v1/admin/panel/sessions", "", nil, 401)
	request("GET", "/v1/admin/panel/sessions", adminToken, nil, 403)
	request("GET", "/v1/admin/rooms", "", nil, 401)
	request("GET", "/v1/admin/rooms", adminToken, nil, 403)
	request("GET", "/v1/admin/game-registry", "", nil, 401)
	request("POST", "/v1/admin/score/delete", "", map[string]any{}, 401)
	request("POST", "/v1/admin/score/delete", adminToken, map[string]any{}, 403)
	request("GET", "/v1/admin/game-registry", adminToken, nil, 403)
	request("PUT", "/v1/admin/game-registry", "", map[string]any{}, 401)
	request("PUT", "/v1/admin/game-registry", adminToken, map[string]any{}, 403)
	request("GET", "/v1/admin/service-probes", "", nil, 401)
	request("GET", "/v1/admin/service-probes", adminToken, nil, 403)
	maintenancePath := "/v1/admin/games/NPWR05636_00/maintenance"
	maintenanceInput := map[string]any{"service": "matching", "enabled": true, "reason": "integration maintenance"}
	request("PATCH", maintenancePath, "", maintenanceInput, 401)
	request("PATCH", maintenancePath, adminToken, maintenanceInput, 403)
	badgePath := "/v1/admin/users/" + otherAccount["id"].(string) + "/plus-badge"
	request("PATCH", badgePath, adminToken, map[string]bool{"enabled": true}, 403)
	moderationPath := "/v1/admin/users/" + otherAccount["id"].(string) + "/status"
	decision := map[string]string{"status": "suspended", "reason": "integration test"}
	request("PATCH", moderationPath, adminToken, decision, 403)
	if _, err := pool.Exec(ctx, `UPDATE users SET administrator=true WHERE email_normalized=$1`, email); err != nil {
		t.Fatal(err)
	}
	hostMetrics := request("GET", "/v1/admin/metrics", adminToken, nil, 200)
	request("GET", "/v1/admin/game-registry", adminToken, nil, 503)
	request("GET", "/v1/admin/panel/sessions", adminToken, nil, 200)
	operations := request("GET", "/v1/admin/operations", adminToken, nil, 200)
	if operations["database"] != "reachable" || operations["games"] == nil || operations["build"] == nil {
		t.Fatal("missing operations metadata")
	}
	if _, ok := hostMetrics["sampled_at"].(string); !ok {
		t.Fatal("missing host metrics timestamp")
	}
	if _, readable := adminHostCPU(); readable {
		if cpu, ok := hostMetrics["cpu_percent"].(float64); !ok || cpu < 0 || cpu > 100 {
			t.Fatalf("invalid host CPU sample: %v", hostMetrics["cpu_percent"])
		}
	}
	request("PATCH", badgePath, adminToken, map[string]bool{}, 400)
	for _, enabled := range []bool{true, false} {
		request("PATCH", badgePath, adminToken, map[string]bool{"enabled": enabled}, 204)
		players := request("GET", "/v1/admin/panel/users?q="+otherAccount["id"].(string), adminToken, nil, 200)
		items := players["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["plus_badge"] != enabled {
			t.Fatalf("player card did not reflect Plus badge %v: %v", enabled, items)
		}
	}
	targetLogin := request("POST", "/v1/auth/login", "", map[string]string{"email": otherEmail, "password": "strong test password"}, 200)
	request("POST", "/v1/admin/users/"+otherAccount["id"].(string)+"/revoke-sessions", adminToken, map[string]string{"reason": "session revocation test"}, 204)
	request("GET", "/v1/profile", targetLogin["access_token"].(string), nil, 401)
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
	timed := map[string]any{"status": "suspended", "reason": "timed test", "until": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	request("PATCH", moderationPath, adminToken, timed, 204)
	if _, err := pool.Exec(ctx, `UPDATE users SET suspended_until=now()-interval '1 second' WHERE id=$1`, otherAccount["id"]); err != nil {
		t.Fatal(err)
	}
	if err := (&server{db: pool}).restoreExpiredSuspensions(ctx); err != nil {
		t.Fatal(err)
	}
	var restored bool
	if err := pool.QueryRow(ctx, `SELECT status='active' AND suspended_until IS NULL FROM users WHERE id=$1`, otherAccount["id"]).Scan(&restored); err != nil || !restored {
		t.Fatalf("timed suspension not restored: %v", err)
	}
	request("GET", "/v1/profile", targetLogin["access_token"].(string), nil, 401)
	var expiryAudits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE target_id=$1 AND action='account.expired'`, otherAccount["id"]).Scan(&expiryAudits); err != nil || expiryAudits != 1 {
		t.Fatalf("expiry audit count %d: %v", expiryAudits, err)
	}
	clientConfig := map[string]any{"name": "Managed Client", "public": false, "redirect_uris": []string{redirect}, "scopes": []string{"profile"}}
	managed := request("PUT", clientPath, adminToken, clientConfig, 201)
	if secret, ok := managed["client_secret"].(string); !ok || len(secret) != 43 {
		t.Fatal("confidential client did not receive a generated secret")
	}
	request("PUT", clientPath, adminToken, clientConfig, 409)
	request("DELETE", clientPath, adminToken, nil, 204)
	var oauthAudited int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE actor_id=$1 AND reason=$2 AND action IN ('oauth.create','oauth.delete')`, registered["id"], "managed-"+id).Scan(&oauthAudited); err != nil || oauthAudited != 2 {
		t.Fatalf("expected OAuth creation/deletion audit, got %d: %v", oauthAudited, err)
	}
	for _, section := range []string{"overview", "users", "reports", "audit", "oauth", "news"} {
		request("GET", "/v1/admin/panel/"+section, adminToken, nil, 200)
	}
	var reportID int64
	if err := pool.QueryRow(ctx, `WITH message AS (
		INSERT INTO messages(sender_id,recipient_id,client_message_id,body) VALUES($1,$2,$3,'Review fixture') RETURNING id
	) INSERT INTO native_message_reports(message_id,reason) SELECT id,'1' FROM message RETURNING message_id`,
		otherAccount["id"], registered["id"], id).Scan(&reportID); err != nil {
		t.Fatal(err)
	}
	reviewPath := fmt.Sprintf("/v1/admin/reports/%d", reportID)
	review := map[string]string{"decision": "dismissed", "note": "integration review"}
	request("PATCH", reviewPath, "", review, 401)
	request("PATCH", reviewPath, adminToken, review, 204)
	request("PATCH", reviewPath, adminToken, review, 409)
	var reviewed bool
	if err := pool.QueryRow(ctx, `SELECT decision='dismissed' AND review_note='integration review' AND reviewer_id=$2 AND reviewed_at IS NOT NULL
		FROM native_message_reports WHERE message_id=$1`, reportID, registered["id"]).Scan(&reviewed); err != nil || !reviewed {
		t.Fatalf("report review was not persisted: %v", err)
	}
	t.Run("What’s New publication lifecycle", func(t *testing.T) {
		var picture bytes.Buffer
		if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 486, 405))); err != nil {
			t.Fatal(err)
		}
		save := func(method, route, state string, imageData []byte, status int) int {
			t.Helper()
			var payload bytes.Buffer
			form := multipart.NewWriter(&payload)
			for name, value := range map[string]string{"title": "Reborn & news", "body": "<script>test</script>", "state": state} {
				if err := form.WriteField(name, value); err != nil {
					t.Fatal(err)
				}
			}
			if imageData != nil {
				file, err := form.CreateFormFile("image", "tile.png")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := file.Write(imageData); err != nil {
					t.Fatal(err)
				}
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(method, route, &payload)
			req.Header.Set("Authorization", "Bearer "+adminToken)
			req.Header.Set("Content-Type", form.FormDataContentType())
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, req)
			if result.Code != status {
				t.Fatalf("save news: %d %s", result.Code, result.Body)
			}
			var item struct{ ID int }
			if status == 200 {
				if err := json.Unmarshal(result.Body.Bytes(), &item); err != nil || item.ID == 0 {
					t.Fatalf("news ID missing: %v", err)
				}
			}
			return item.ID
		}
		get := func(route string, status int) *httptest.ResponseRecorder {
			t.Helper()
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, httptest.NewRequest("GET", route, nil))
			if result.Code != status {
				t.Fatalf("GET %s: %d", route, result.Code)
			}
			return result
		}
		const newsAPI = "/v1/admin/news"
		const feed = "/nsx/view/c/NSXWSV/NSXWSV-PN.P3.US-WHATSNEW00000001.xml"
		save("POST", newsAPI, "published", []byte("invalid"), 400)
		newsID := save("POST", newsAPI, "draft", picture.Bytes(), 200)
		article := fmt.Sprintf("/nsx/whatsnew/news/%d", newsID)
		edit := fmt.Sprintf("%s/%d", newsAPI, newsID)
		get(article+"/image", 404)
		if strings.Contains(get(feed, 200).Body.String(), article) {
			t.Fatal("draft appeared in XMB feed")
		}
		save("PUT", edit, "published", nil, 200)
		text := get(feed, 200).Body.String()
		if !strings.Contains(text, article) || !strings.Contains(text, "Grand Theft Auto V") {
			t.Fatal("published article or built-in tile missing from feed")
		}
		_, imagePath, ok := strings.Cut(text, article+"/")
		revision, _, suffix := strings.Cut(imagePath, "/tile.png</url>")
		if !ok || !suffix {
			t.Fatal("published tile has no PNG URL")
		}
		if text := get(article, 200).Body.String(); !strings.Contains(text, "&lt;script&gt;") || strings.Contains(text, "<script>") {
			t.Fatal("article text was not HTML-escaped")
		}
		if result := get(article+"/"+revision+"/tile.png", 200); result.Header().Get("Content-Type") != "image/png" || !bytes.Equal(result.Body.Bytes(), picture.Bytes()) {
			t.Fatal("published image did not match upload")
		}
		save("PUT", edit, "draft", nil, 200)
		get(article, 404)
		get(article+"/"+revision+"/tile.png", 404)
		if strings.Contains(get(feed, 200).Body.String(), article) {
			t.Fatal("unpublished article remained in XMB feed")
		}
	})
}
