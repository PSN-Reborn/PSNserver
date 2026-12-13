package compat

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type NativeAuthenticator func(context.Context, string, string) (TicketIdentity, error)

var ErrNativeCredentials = errors.New("invalid native credentials")
var nativeServiceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,24}$`)

func RegisterNative(mux *http.ServeMux, signer *NativeTicketSigner, authenticate NativeAuthenticator, registration ...*NativeRegistration) {
	registerNative(mux, signer, authenticate, NativeCAM{}, registration...)
}

type NativeCAM struct {
	Preferences NativeAccountPreferences
	Name        NativeAccountName
	Address     NativeAccountAddress
}

func RegisterNativeWithCAM(mux *http.ServeMux, signer *NativeTicketSigner, authenticate NativeAuthenticator, registration *NativeRegistration, account NativeCAM) {
	registerNative(mux, signer, authenticate, account, registration)
}

func registerNative(mux *http.ServeMux, signer *NativeTicketSigner, authenticate NativeAuthenticator, account NativeCAM, registration ...*NativeRegistration) {
	mux.HandleFunc("POST /native/{service}/getCountries.action", serveCountries)
	mux.HandleFunc("POST /native/store/crGuestSess.action", serveGuestSession)
	mux.HandleFunc("POST /native/store/delSess.action", serveGuestLogout)
	mux.HandleFunc("POST /nav/auth", func(w http.ResponseWriter, r *http.Request) {
		serveNavAuth(w, r, signer, authenticate)
	})
	if signer != nil && authenticate != nil {
		cam := &nativeAccountManagement{authenticate: authenticate, sessions: make(map[string]nativeAccountManagementSession)}
		mux.HandleFunc("POST /native/cam/authenticate.action", func(w http.ResponseWriter, r *http.Request) {
			serveBindAccount(w, r, signer, authenticate, true, cam.start)
		})
		mux.HandleFunc("POST /native/cam/verifyAccountPass.action", cam.verifyPassword)
		mux.HandleFunc("POST /native/cam/delSess.action", cam.logout)
		mux.HandleFunc("POST /native/cam/getProv.action", cam.provinces)
		if account.Preferences != nil {
			mux.HandleFunc("POST /native/cam/getOptIn.action", cam.optIn(account.Preferences, false))
			mux.HandleFunc("POST /native/cam/setOptIn.action", cam.optIn(account.Preferences, true))
		}
		if account.Name != nil {
			mux.HandleFunc("POST /native/cam/getName.action", cam.name(account.Name, false))
			mux.HandleFunc("POST /native/cam/setName.action", cam.name(account.Name, true))
		}
		if account.Address != nil {
			mux.HandleFunc("POST /native/cam/getResAddr.action", cam.address(account.Address, false))
			mux.HandleFunc("POST /native/cam/setResAddr.action", cam.address(account.Address, true))
		}
		var wizard *registrationWizard
		if len(registration) > 0 && registration[0] != nil {
			wizard = &registrationWizard{backend: registration[0], signer: signer, attempts: make(map[string]*registrationAttempt)}
			mux.HandleFunc("POST /native/reg/setOid.action", wizard.setOnlineID)
			mux.HandleFunc("POST /native/reg/verifyOid.action", wizard.verifyOnlineID)
			mux.HandleFunc("POST /native/reg/submitReg.action", wizard.submit)
			mux.HandleFunc("POST /native/reg/delSess.action", wizard.delete)
		}
		mux.HandleFunc("POST /native/reg/startReg.action", wizard.start)
		mux.HandleFunc("POST /native/reg/getSecQ.action", serveSecurityQuestions)
		mux.HandleFunc("POST /native/reg/acptEula.action", wizard.acceptNotice)
		mux.HandleFunc("POST /native/reg/setCred.action", wizard.setCredentials)
		mux.HandleFunc("POST /native/reg/setName.action", wizard.setName)
		mux.HandleFunc("POST /native/reg/getProv.action", serveRegistrationProvinces)
		mux.HandleFunc("POST /native/reg/setResAddr.action", wizard.setAddress)
		mux.HandleFunc("POST /native/reg/setOptIn.action", wizard.setOptIn)
		for _, route := range []string{"/native/reg/bindAccount.action", "/native/reg/authenticate.action"} {
			mux.HandleFunc("POST "+route, func(w http.ResponseWriter, r *http.Request) {
				serveBindAccount(w, r, signer, authenticate, route != "/native/reg/bindAccount.action", nil)
			})
		}
	}
}

func (wizard *registrationWizard) acceptNotice(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	if wizard != nil && !wizard.completeStep(w, r, registrationNotice) {
		return
	}
	writeNativeReply(w, make([]byte, 4))
}

var nativeSecurityQuestions = [...]string{
	"What was the name of your first pet?",
	"What was the name of your first school?",
	"In what city were you born?",
}

func (wizard *registrationWizard) setCredentials(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	form := r.PostForm
	// RegCam prefixes credential fields with account.; some fields are optional
	// on the wire, but the adult registration form requires all four.
	for _, key := range [...]string{"account.loginName", "account.password", "account.securityQuestion", "account.securityAnswer"} {
		if len(form[key]) != 1 {
			slog.InfoContext(r.Context(), "XMB registration credential fields rejected", "field", key)
			writeNativeReply(w, []byte{0, 0x46, 0, 0})
			return
		}
	}
	email := form.Get("account.loginName")
	password := form.Get("account.password")
	question, questionErr := strconv.Atoi(form.Get("account.securityQuestion"))
	answer := strings.TrimSpace(form.Get("account.securityAnswer"))
	address, emailErr := mail.ParseAddress(email)
	validEmail := emailErr == nil && address.Address == email && len(email) <= 254
	// The stock XMB form advertises an eight-character minimum.
	validPassword := len(password) >= 8 && len(password) <= 128
	validQuestion := questionErr == nil && question >= 1 && question <= len(nativeSecurityQuestions) && answer != ""
	if !validEmail || !validPassword || !validQuestion {
		slog.InfoContext(r.Context(), "XMB registration credential validation failed", "email_valid", validEmail,
			"password_length_valid", validPassword, "security_question_valid", validQuestion)
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	if wizard != nil && !wizard.saveCredentials(w, r, strings.ToLower(email), password) {
		return
	}
	writeNativeReply(w, make([]byte, 4))
}

func (wizard *registrationWizard) setName(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	form := r.PostForm
	for _, key := range [...]string{"account.firstName", "account.lastName"} {
		if len(form[key]) != 1 || !validNativeName(form.Get(key)) {
			writeNativeReply(w, []byte{0, 0x46, 0, 0})
			return
		}
	}
	gender := form.Get("account.gender")
	if form.Has("account.gender") && (len(form["account.gender"]) != 1 || (gender != "m" && gender != "f")) {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	if wizard != nil {
		name := NativeName{First: strings.TrimSpace(form.Get("account.firstName")), Last: strings.TrimSpace(form.Get("account.lastName"))}
		attempt := wizard.lockAttempt(w, r)
		if attempt == nil {
			return
		}
		defer attempt.Unlock()
		if len(name.First)+len(name.Last)+1 > 64 || attempt.submitted {
			writeRegistrationError(w)
			return
		}
		attempt.name = name
	}
	writeNativeReply(w, make([]byte, 4))
}

func (wizard *registrationWizard) setOptIn(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	// Either flag can be omitted. This test service sends no marketing messages.
	for _, key := range [...]string{"scexOptinFlag", "affiliatesOptinFlag"} {
		if values, present := r.PostForm[key]; present &&
			(len(values) != 1 || (values[0] != "true" && values[0] != "false")) {
			writeNativeReply(w, []byte{0, 0x46, 0, 0})
			return
		}
	}
	if wizard != nil && !wizard.completeStep(w, r, registrationOptIn) {
		return
	}
	writeNativeReply(w, make([]byte, 4))
}

func (wizard *registrationWizard) setAddress(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil || len(r.PostForm) == 0 {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	// Acknowledge the test wizard step without retaining residential data.
	if wizard != nil && !wizard.completeStep(w, r, registrationAddress) {
		return
	}
	writeNativeReply(w, make([]byte, 4))
}

func (cam *nativeAccountManagement) provinces(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	if _, ok := cam.session(r); !ok {
		writeNativeReply(w, []byte{0, 0x14, 0, 0})
		return
	}
	writeUSProvinces(w, r)
}

func serveRegistrationProvinces(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	writeUSProvinces(w, r)
}

func writeUSProvinces(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	writeNativeReply(w, nativeUSProvinces)
}

var nativeUSProvinces = makeUSProvinceReply()

func makeUSProvinceReply() []byte {
	const provinceTag, nameTag, cityTag = 0x37, 0x36, 0x3b
	states := [...]struct{ code, name string }{
		{"AL", "Alabama"}, {"AK", "Alaska"}, {"AZ", "Arizona"}, {"AR", "Arkansas"},
		{"CA", "California"}, {"CO", "Colorado"}, {"CT", "Connecticut"}, {"DE", "Delaware"},
		{"DC", "District of Columbia"}, {"FL", "Florida"}, {"GA", "Georgia"}, {"HI", "Hawaii"},
		{"ID", "Idaho"}, {"IL", "Illinois"}, {"IN", "Indiana"}, {"IA", "Iowa"},
		{"KS", "Kansas"}, {"KY", "Kentucky"}, {"LA", "Louisiana"}, {"ME", "Maine"},
		{"MD", "Maryland"}, {"MA", "Massachusetts"}, {"MI", "Michigan"}, {"MN", "Minnesota"},
		{"MS", "Mississippi"}, {"MO", "Missouri"}, {"MT", "Montana"}, {"NE", "Nebraska"},
		{"NV", "Nevada"}, {"NH", "New Hampshire"}, {"NJ", "New Jersey"}, {"NM", "New Mexico"},
		{"NY", "New York"}, {"NC", "North Carolina"}, {"ND", "North Dakota"}, {"OH", "Ohio"},
		{"OK", "Oklahoma"}, {"OR", "Oregon"}, {"PA", "Pennsylvania"}, {"RI", "Rhode Island"},
		{"SC", "South Carolina"}, {"SD", "South Dakota"}, {"TN", "Tennessee"}, {"TX", "Texas"},
		{"UT", "Utah"}, {"VT", "Vermont"}, {"VA", "Virginia"}, {"WA", "Washington"},
		{"WV", "West Virginia"}, {"WI", "Wisconsin"}, {"WY", "Wyoming"},
	}
	var entries []byte
	for _, state := range states {
		// RegCam reads a 65-byte code, then the name and a required city list.
		value := make([]byte, 65)
		copy(value, state.code)
		value = appendNativeElement(value, nameTag, append([]byte(state.name), 0))
		value = appendNativeList(value, cityTag, 0, nil)
		entries = appendNativeElement(entries, provinceTag, value)
	}
	return appendNativeList(make([]byte, 4), provinceTag, uint16(len(states)), entries)
}

func serveSecurityQuestions(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	const questionTag = 0x61
	var entries []byte
	for i, question := range nativeSecurityQuestions {
		// RegCam reads a 32-bit question ID followed by a text element.
		value := binary.BigEndian.AppendUint32(nil, uint32(i+1))
		value = appendNativeElement(value, 0x60, append([]byte(question), 0))
		entries = appendNativeElement(entries, questionTag, value)
	}
	writeNativeReply(w, appendNativeList(make([]byte, 4), questionTag, uint16(len(nativeSecurityQuestions)), entries))
}

func (wizard *registrationWizard) start(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	settings := make([]byte, 0x3c)
	form := r.PostForm
	country := form.Get("country")
	year, month, day := form.Get("yob"), form.Get("mob"), form.Get("dob")
	// RegCam 4.93 can namespace date fields with a period-delimited prefix.
	if !form.Has("yob") && !form.Has("mob") && !form.Has("dob") {
		var foundDate bool
		var namespacedCountry string
		for key, values := range form {
			prefix, found := strings.CutSuffix(key, ".yob")
			if !found || len(values) != 1 || len(form[prefix+".mob"]) != 1 || len(form[prefix+".dob"]) != 1 {
				continue
			}
			if foundDate {
				year, month, day = "", "", ""
				namespacedCountry = ""
				break
			}
			foundDate = true
			year, month, day = values[0], form.Get(prefix+".mob"), form.Get(prefix+".dob")
			if len(form[prefix+".country"]) == 1 {
				namespacedCountry = form.Get(prefix + ".country")
			}
		}
		if !form.Has("country") {
			country = namespacedCountry
		}
	}
	adult := nativeAdultBirthDate(year, month, day, time.Now().UTC())
	if adult {
		// Account type 1 selects the master-account flow in RegCam 4.93.
		binary.BigEndian.PutUint32(settings[12:16], 1)
	}
	if strings.EqualFold(country, "us") {
		// RegCam uses this field to build the street, city, state, and ZIP inputs.
		binary.BigEndian.PutUint32(settings[4:8], 1)
	}
	if wizard != nil && adult && !wizard.begin(w, r, strings.ToLower(country)) {
		return
	}
	writeNativeReply(w, appendNativeElement(make([]byte, 4), 0x5f, settings))
}

func nativeAdultBirthDate(yearValue, monthValue, dayValue string, now time.Time) bool {
	year, yearErr := strconv.Atoi(yearValue)
	month, monthErr := strconv.Atoi(monthValue)
	day, dayErr := strconv.Atoi(dayValue)
	if yearErr != nil || monthErr != nil || dayErr != nil || year < 1 || year > now.Year() || month < 1 || month > 12 || day < 1 || day > 31 {
		return false
	}
	birth := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	return birth.Month() == time.Month(month) && !birth.AddDate(18, 0, 0).After(now)
}

func serveBindAccount(w http.ResponseWriter, r *http.Request, signer *NativeTicketSigner, authenticate NativeAuthenticator, accountManagement bool, startSession func(http.ResponseWriter, string, TicketIdentity) error) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	login := nativeSignInID(r.PostForm.Get("username"))
	password := r.PostForm.Get("password")
	id, err := authenticate(r.Context(), login, password)
	if errors.Is(err, ErrNativeCredentials) {
		if accountManagement {
			slog.InfoContext(r.Context(), "XMB account management authentication rejected", "login_present", login != "", "password_present", password != "")
		}
		writeNativeReply(w, []byte{0, 0x14, 0, 0})
		return
	}
	if err != nil {
		http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
		return
	}
	if startSession != nil && startSession(w, login, id) != nil {
		http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
		return
	}
	value := make([]byte, 0x38)
	copy(value[:8], accountHash(id.AccountID))
	copy(value[8:25], id.OnlineID)
	copy(value[25:28], "us")
	copy(value[28:34], "en")
	if accountManagement {
		// RegCam copies this master-account flag into the Account Information selector.
		binary.BigEndian.PutUint32(value[0x22:0x26], 1)
	}
	value = appendNativeElement(value, 0x5d, signer.bindingCredential(id))
	reply := appendNativeElement(make([]byte, 4), 0x5e, value)
	if accountManagement {
		// RegCam maps the wire value 1 to age group 3 (adult).
		settings := make([]byte, 0x3c)
		binary.BigEndian.PutUint32(settings[0x0c:0x10], 1)
		reply = appendNativeElement(reply, 0x5f, settings)
		service := appendNativeList(make([]byte, 0x1e), 0x15, 0, nil)
		service = appendNativeElement(service, 0x7d, nil)
		service = appendNativeElement(service, 0x7e, nil)
		reply = appendNativeList(reply, 0x16, 1, appendNativeElement(nil, 0x16, service))
	}
	writeNativeReply(w, reply)
}

const nativeCAMCookie = "psnreborn-cam"

type nativeAccountManagementSession struct {
	login, accountID string
	epoch            int64
	expires          time.Time
}

type nativeAccountManagement struct {
	authenticate NativeAuthenticator
	mu           sync.Mutex
	sessions     map[string]nativeAccountManagementSession
}

type NativeOptIn struct {
	PlayStation *bool
	Affiliates  *bool
}

// NativeAccountPreferences reads preferences when both flags are nil, or updates the supplied flags.
// The backend must check that the account is active and its epoch still matches.
type NativeAccountPreferences func(context.Context, string, int64, NativeOptIn) (playStation, affiliates bool, err error)

func (cam *nativeAccountManagement) session(r *http.Request) (nativeAccountManagementSession, bool) {
	cookie, err := r.Cookie(nativeCAMCookie)
	if err != nil {
		return nativeAccountManagementSession{}, false
	}
	cam.mu.Lock()
	session := cam.sessions[cookie.Value]
	cam.mu.Unlock()
	return session, time.Now().Before(session.expires)
}

func (cam *nativeAccountManagement) optIn(preferences NativeAccountPreferences, update bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			http.Error(w, "HTTPS required", http.StatusForbidden)
			return
		}
		session, ok := cam.session(r)
		if !ok {
			writeNativeReply(w, []byte{0, 0x14, 0, 0})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			writeNativeReply(w, []byte{0, 0x46, 0, 0})
			return
		}
		var flags NativeOptIn
		if update {
			for key, flag := range map[string]**bool{"scexOptinFlag": &flags.PlayStation, "affiliatesOptinFlag": &flags.Affiliates} {
				values, present := r.PostForm[key]
				if !present {
					continue
				}
				if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
					writeNativeReply(w, []byte{0, 0x46, 0, 0})
					return
				}
				value := values[0] == "true"
				*flag = &value
			}
		}
		playStation, affiliates, err := preferences(r.Context(), session.accountID, session.epoch, flags)
		if errors.Is(err, ErrNativeCredentials) {
			writeNativeReply(w, []byte{0, 0x14, 0, 0})
			return
		}
		if err != nil {
			http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
			return
		}
		reply := make([]byte, 4)
		if !update {
			// CAM dispatch state 9 calls RegCam 0xD8B18 for element 0x68.
			// The UI tests whether each big-endian word equals 2 (opted in).
			payload := make([]byte, 8)
			payload[3], payload[7] = 1, 1
			if playStation {
				payload[3] = 2
			}
			if affiliates {
				payload[7] = 2
			}
			reply = appendNativeElement(reply, 0x68, payload)
		}
		writeNativeReply(w, reply)
	}
}

func (cam *nativeAccountManagement) start(w http.ResponseWriter, login string, id TicketIdentity) error {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}
	key, now := hex.EncodeToString(token[:]), time.Now()
	const lifetime = 15 * time.Minute
	cam.mu.Lock()
	for key, session := range cam.sessions {
		if !now.Before(session.expires) {
			delete(cam.sessions, key)
		}
	}
	if len(cam.sessions) >= 4096 {
		cam.mu.Unlock()
		return errors.New("account management session capacity reached")
	}
	cam.sessions[key] = nativeAccountManagementSession{login: login, accountID: id.AccountID, epoch: id.Epoch, expires: now.Add(lifetime)}
	cam.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: nativeCAMCookie, Value: key, Path: "/native/cam/", MaxAge: int(lifetime.Seconds()), Secure: true, HttpOnly: true})
	return nil
}

func (cam *nativeAccountManagement) verifyPassword(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	session, ok := cam.session(r)
	if !ok {
		writeNativeReply(w, []byte{0, 0x14, 0, 0})
		return
	}
	password := r.PostForm.Get("password")
	if password == "" {
		password = r.PostForm.Get("currentPassword")
	}
	id, err := cam.authenticate(r.Context(), session.login, password)
	if err != nil && !errors.Is(err, ErrNativeCredentials) {
		http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
		return
	}
	if err != nil || id.AccountID != session.accountID || id.Epoch != session.epoch {
		slog.InfoContext(r.Context(), "XMB account management password verification rejected", "session_cookie_present", true, "password_present", password != "")
		writeNativeReply(w, []byte{0, 0x14, 0, 0})
		return
	}
	writeNativeReply(w, make([]byte, 4))
}

func (cam *nativeAccountManagement) logout(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	if cookie, err := r.Cookie(nativeCAMCookie); err == nil {
		cam.mu.Lock()
		delete(cam.sessions, cookie.Value)
		cam.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: nativeCAMCookie, Path: "/native/cam/", MaxAge: -1, Secure: true, HttpOnly: true})
	writeNativeReply(w, make([]byte, 4))
}

func serveNavAuth(w http.ResponseWriter, r *http.Request, signer *NativeTicketSigner, authenticate NativeAuthenticator) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil || r.PostForm.Get("type") != "0" {
		writeNavError(w, 1)
		return
	}
	service := r.PostForm.Get("serviceid")
	if service == clockServiceID {
		value, err := clockTicket(time.Now())
		writeNavTicket(w, value, err)
		return
	}
	console, err := hex.DecodeString(r.PostForm.Get("consoleid"))
	if signer == nil || authenticate == nil || !nativeServiceID.MatchString(service) || err != nil || len(console) != 32 {
		writeNavError(w, 1)
		return
	}
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	id, err := authenticate(r.Context(), nativeSignInID(r.PostForm.Get("loginid")), r.PostForm.Get("password"))
	if errors.Is(err, ErrNativeCredentials) {
		// PS3 4.93 uses reason 0x21 to show Sony's device setup password screen.
		// Reborn accepts its own account password, so use the generic sign-in error.
		writeNavError(w, 0x14)
		return
	}
	if err != nil {
		http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
		return
	}
	id.Service = service
	value, err := signer.issue(id, time.Now(), 15*time.Minute)
	writeNavTicket(w, value, err)
}

// XMB 4.93 can prefix the sign-in ID with one non-NUL ASCII control byte.
func nativeSignInID(login string) string {
	if len(login) > 0 && (login[0] > 0 && login[0] < ' ' || login[0] == 0x7f) {
		return login[1:]
	}
	return login
}

func writeNavTicket(w http.ResponseWriter, value []byte, err error) {
	if err != nil {
		http.Error(w, "ticket issuance failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/x-i-5-ticket")
	w.Header().Set("X-I-5-Status", "OK")
	w.Header().Set("X-I-5-Version", "4.0")
	w.Header().Set("Content-Length", strconv.Itoa(len(value)))
	_, _ = w.Write(value)
}

func writeNavError(w http.ResponseWriter, reason byte) {
	w.Header().Set("Content-Type", "application/x-i-5-ticket")
	w.Header().Set("X-I-5-Status", fmt.Sprintf("NG; reason=%02x", reason))
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusOK)
}

var nativeCountries = makeCountryReply()

func serveCountries(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("service") {
	case "reg", "cam", "store", "upgrade", "pwd":
	default:
		http.NotFound(w, r)
		return
	}
	writeNativeReply(w, nativeCountries)
}

func writeNativeReply(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

func makeCountryReply() []byte {
	// Advertise only the English locales backed by the current account setup.
	var entries []byte
	for _, country := range []struct {
		code   string
		region uint32
		name   string
	}{
		{"us", 1, "United States"},
		{"gb", 2, "United Kingdom"},
	} {
		value := make([]byte, 11)
		copy(value, country.code)
		binary.BigEndian.PutUint32(value[3:], country.region)

		language := [8]byte{'e', 'n'}
		name := [71]byte{'e', 'n'}
		copy(name[6:], country.name)
		value = appendNativeList(value, 0x5c, 1, appendNativeElement(nil, 0x5c, language[:]))
		value = appendNativeList(value, 0x9b, 1, appendNativeElement(nil, 0x9b, name[:]))
		entries = appendNativeElement(entries, 0x5b, value)
	}
	return appendNativeList(make([]byte, 4), 0x5b, 2, entries)
}

func appendNativeElement(dst []byte, tag uint16, value []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, tag)
	dst = binary.BigEndian.AppendUint16(dst, uint16(len(value)))
	return append(dst, value...)
}

func appendNativeList(dst []byte, tag, count uint16, entries []byte) []byte {
	value := binary.BigEndian.AppendUint16(nil, tag)
	value = binary.BigEndian.AppendUint16(value, count)
	return appendNativeElement(dst, 1, append(value, entries...))
}
