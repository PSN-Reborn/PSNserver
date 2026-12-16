package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
)

func TestNativeRegistrationCreatesAccountAtConfirm(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, os.Getenv("PSN_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "ticket.pem")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	signer, err := compat.LoadNativeTicketSigner(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{db: pool, cfg: config.Config{NativeProfileHost: "psn.example.test"}, passwordSlots: make(chan struct{}, 2)}
	mux := http.NewServeMux()
	compat.RegisterNative(mux, signer, s.nativeAuthenticate, s.nativeRegistration())
	s.registerSwordfish(mux, signer)
	post := func(action, form string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "https://example.test/native/reg/"+action+".action", strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: HTTP %d", action, w.Code)
		}
		return w
	}
	start := func() *http.Cookie {
		t.Helper()
		cookies := post("startReg", ".country=us&.yob=1991&.mob=4&.dob=3", nil).Result().Cookies()
		if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly {
			t.Fatal("missing secure registration cookie")
		}
		return cookies[0]
	}
	cookie, other := start(), start()
	randomID, err := auth.NewID()
	if err != nil {
		t.Fatal(err)
	}
	email, onlineID, password := randomID+"@example.test", "T"+randomID[:8], "T9est123"
	credentials := url.Values{"account.loginName": {email}, "account.password": {password}, "account.securityQuestion": {"1"}, "account.securityAnswer": {"test"}}
	for _, step := range []struct{ action, form string }{
		{"acptEula", ""}, {"setCred", credentials.Encode()}, {"setOid", "account.psHandle=" + onlineID},
		{"setName", "account.firstName=Test&account.lastName=Player"}, {"setResAddr", "address.zipCode=90001"}, {"setOptIn", "scexOptinFlag=false"},
	} {
		if body := post(step.action, step.form, cookie).Body.Bytes(); !bytes.Equal(body, make([]byte, 4)) {
			t.Fatalf("%s: %x", step.action, body)
		}
	}
	if body := post("submitReg", "", other).Body.Bytes(); !bytes.Equal(body, []byte{0, 0x46, 0, 0}) {
		t.Fatalf("unrelated session was accepted: %x", body)
	}
	var count int
	countAccounts := func(want int) {
		t.Helper()
		err := pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE email_normalized=$1`, email).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("account count = %d, want %d: %v", count, want, err)
		}
	}
	countAccounts(0)
	body := post("submitReg", "", cookie).Body.Bytes()
	if len(body) < 64 || binary.BigEndian.Uint16(body[4:6]) != 0x70 {
		t.Fatalf("invalid registration reply: %x", body)
	}
	// RegCam requires the service details list header after tag 0x6e, even with zero entries.
	if !bytes.HasSuffix(body, []byte{0, 0x6e, 0, 0, 0, 1, 0, 4, 0, 0x6d, 0, 0}) {
		t.Fatal("missing empty service details list in registration reply")
	}
	if retry := post("submitReg", "transactionId=0", cookie).Body.Bytes(); !bytes.Equal(body, retry) {
		t.Fatal("Confirm retry changed the reply")
	}
	countAccounts(1)
	identity, err := s.nativeAuthenticate(ctx, email, password)
	if err != nil || identity.OnlineID != onlineID {
		t.Fatalf("created account cannot authenticate: %v", err)
	}
	var displayName string
	err = pool.QueryRow(ctx, `SELECT display_name FROM users JOIN profiles ON profiles.user_id=users.id WHERE users.id=$1`, identity.AccountID).Scan(&displayName)
	if err != nil || displayName != "Test Player" {
		t.Fatalf("profile was not created with the account: %v", err)
	}

	form := url.Values{
		"type": {"0"}, "serviceid": {"NPWR05636_00"}, "consoleid": {strings.Repeat("00", 32)},
		"loginid": {email}, "password": {password},
	}
	nav := httptest.NewRequest(http.MethodPost, "https://example.test/nav/auth", strings.NewReader(form.Encode()))
	nav.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	issued := httptest.NewRecorder()
	mux.ServeHTTP(issued, nav)
	if issued.Code != http.StatusOK || issued.Header().Get("X-I-5-Status") != "OK" {
		t.Fatalf("NAV ticket issuance: HTTP %d, status %q", issued.Code, issued.Header().Get("X-I-5-Status"))
	}
	accounts := NewGameAccounts(pool, signer)
	request := func(method, path string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		accounts.ServeHTTP(response, httptest.NewRequest(method, path, bytes.NewReader(body)))
		if response.Code != status {
			t.Fatalf("%s %s: HTTP %d, want %d", method, path, response.Code, status)
		}
		return response
	}
	ticket := issued.Body.Bytes()
	verified := request(http.MethodPost, "/ticket", ticket, http.StatusOK)
	for _, path := range []string{"/account/" + identity.AccountID, "/online/" + strings.ToLower(onlineID)} {
		lookup := request(http.MethodGet, path, nil, http.StatusOK)
		if lookup.Body.String() != verified.Body.String() {
			t.Fatal("ticket and account lookup returned different identities")
		}
	}
	tampered := bytes.Clone(ticket)
	tampered[len(tampered)-1] ^= 1
	request(http.MethodPost, "/ticket", tampered, http.StatusUnauthorized)
	storeRequest := func(method, scheme, path string, body url.Values, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, scheme+"://psn.example.test"+swordfishPath+path, strings.NewReader(body.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("Store %s %s: HTTP %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	storeForm := func(raw []byte) url.Values {
		return url.Values{"ticket": {base64.StdEncoding.EncodeToString(raw)}, "duid": {strings.Repeat("00", 32)}}
	}
	storeRequest("POST", "https", "user/session", storeForm(ticket), nil, http.StatusUnauthorized)
	form.Set("serviceid", swordfishService)
	nav = httptest.NewRequest(http.MethodPost, "https://example.test/nav/auth", strings.NewReader(form.Encode()))
	nav.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	issued = httptest.NewRecorder()
	mux.ServeHTTP(issued, nav)
	if issued.Code != http.StatusOK || issued.Header().Get("X-I-5-Status") != "OK" {
		t.Fatalf("Store ticket issuance: HTTP %d", issued.Code)
	}
	storeTicket := issued.Body.Bytes()
	tamperedStoreTicket := bytes.Clone(storeTicket)
	tamperedStoreTicket[len(tamperedStoreTicket)-1] ^= 1
	storeRequest("POST", "https", "user/session", storeForm(tamperedStoreTicket), nil, http.StatusUnauthorized)
	storeRequest("POST", "http", "user/session", storeForm(storeTicket), nil, http.StatusForbidden)
	storeRequest("GET", "https", "user/profile", nil, nil, http.StatusUnauthorized)
	session := storeRequest("POST", "https", "user/session", storeForm(storeTicket), nil, http.StatusOK)
	var bootstrap struct {
		SessionURL string `json:"sessionUrl"`
		OnlineID   string `json:"onlineId"`
	}
	if err := json.Unmarshal(session.Body.Bytes(), &bootstrap); err != nil || bootstrap.OnlineID != onlineID || bootstrap.SessionURL != "https://psn.example.test"+swordfishPath {
		t.Fatalf("invalid Store bootstrap: %v", err)
	}
	storeCookies := session.Result().Cookies()
	if len(storeCookies) != 1 || !storeCookies[0].Secure || !storeCookies[0].HttpOnly || storeCookies[0].Path != swordfishPath {
		t.Fatal("missing secure Store cookie")
	}
	profile := storeRequest("GET", "https", "user/profile", nil, storeCookies[0], http.StatusOK)
	var storeProfile map[string]string
	if err := json.Unmarshal(profile.Body.Bytes(), &storeProfile); err != nil || storeProfile["onlineid"] != onlineID {
		t.Fatalf("invalid Store profile: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET account_epoch=account_epoch+1 WHERE id=$1`, identity.AccountID); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, "/ticket", ticket, http.StatusUnauthorized)
	storeRequest("POST", "https", "user/session", storeForm(storeTicket), nil, http.StatusUnauthorized)
	storeRequest("GET", "https", "user/profile", nil, storeCookies[0], http.StatusUnauthorized)
}
