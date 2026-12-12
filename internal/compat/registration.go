package compat

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
)

const registrationCookie = "psnreborn-reg"
const registrationTTL = 30 * time.Minute

type registrationStep uint8

const (
	registrationNotice registrationStep = 1 << iota
	registrationAddress
	registrationOptIn
)

var ErrNativeRegistrationConflict = errors.New("email or online ID already exists")

type NativeRegistration struct {
	HashPassword      func(string) (string, error)
	OnlineIDAvailable func(context.Context, string) (bool, error)
	CreateAccount     func(ctx context.Context, id, email, onlineID, displayName, hash string) error
}

type registrationWizard struct {
	backend  *NativeRegistration
	signer   *NativeTicketSigner
	mu       sync.Mutex
	attempts map[string]*registrationAttempt
}

type registrationAttempt struct {
	sync.Mutex
	expires                                time.Time
	timer                                  *time.Timer
	id, email, hash, onlineID, displayName string
	submitted                              bool
	committed                              bool
	steps                                  registrationStep
}

func (wizard *registrationWizard) completeStep(w http.ResponseWriter, r *http.Request, step registrationStep) bool {
	attempt := wizard.lockAttempt(w, r)
	if attempt == nil {
		return false
	}
	defer attempt.Unlock()
	attempt.steps |= step
	return true
}

func writeRegistrationError(w http.ResponseWriter) {
	writeNativeReply(w, []byte{0, 0x46, 0, 0})
}

func (wizard *registrationWizard) begin(w http.ResponseWriter, r *http.Request, country string) bool {
	if country != "us" && country != "gb" {
		writeRegistrationError(w)
		return false
	}
	token, err := auth.NewToken()
	if err != nil {
		writeRegistrationError(w)
		return false
	}
	id, err := auth.NewID()
	if err != nil {
		writeRegistrationError(w)
		return false
	}
	wizard.remove(r)
	wizard.mu.Lock()
	defer wizard.mu.Unlock()
	if len(wizard.attempts) >= 1024 {
		writeRegistrationError(w)
		return false
	}
	attempt := &registrationAttempt{id: id, expires: time.Now().Add(registrationTTL)}
	wizard.attempts[token] = attempt
	attempt.timer = time.AfterFunc(registrationTTL, func() {
		wizard.mu.Lock()
		defer wizard.mu.Unlock()
		delete(wizard.attempts, token)
	})
	http.SetCookie(w, &http.Cookie{Name: registrationCookie, Value: token, Path: "/native/reg/",
		MaxAge: int(registrationTTL.Seconds()), Secure: true, HttpOnly: true})
	return true
}

func (wizard *registrationWizard) lockAttempt(w http.ResponseWriter, r *http.Request) *registrationAttempt {
	cookie, err := r.Cookie(registrationCookie)
	if err == nil {
		wizard.mu.Lock()
		attempt := wizard.attempts[cookie.Value]
		wizard.mu.Unlock()
		if attempt != nil {
			attempt.Lock()
			if time.Now().Before(attempt.expires) {
				return attempt
			}
			attempt.Unlock()
		}
	}
	writeRegistrationError(w)
	return nil
}

func (wizard *registrationWizard) remove(r *http.Request) {
	cookie, err := r.Cookie(registrationCookie)
	if err != nil {
		return
	}
	wizard.mu.Lock()
	attempt := wizard.attempts[cookie.Value]
	delete(wizard.attempts, cookie.Value)
	wizard.mu.Unlock()
	if attempt != nil {
		attempt.timer.Stop()
		attempt.Lock()
		defer attempt.Unlock()
		attempt.expires = time.Time{}
	}
}

func (wizard *registrationWizard) delete(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	wizard.remove(r)
	http.SetCookie(w, &http.Cookie{Name: registrationCookie, Path: "/native/reg/", MaxAge: -1, Secure: true, HttpOnly: true})
	writeNativeReply(w, make([]byte, 4))
}

func (wizard *registrationWizard) saveCredentials(w http.ResponseWriter, r *http.Request, email, password string) bool {
	attempt := wizard.lockAttempt(w, r)
	if attempt == nil {
		slog.InfoContext(r.Context(), "XMB registration credentials have no active session")
		return false
	}
	defer attempt.Unlock()
	if attempt.submitted {
		writeRegistrationError(w)
		return false
	}
	hash, err := wizard.backend.HashPassword(password)
	if err != nil {
		slog.InfoContext(r.Context(), "XMB registration could not stage password hash")
		writeRegistrationError(w)
		return false
	}
	attempt.email, attempt.hash = email, hash
	return true
}

func (wizard *registrationWizard) setOnlineID(w http.ResponseWriter, r *http.Request) {
	wizard.checkOnlineID(w, r, true)
}

func (wizard *registrationWizard) verifyOnlineID(w http.ResponseWriter, r *http.Request) {
	wizard.checkOnlineID(w, r, false)
}

func (wizard *registrationWizard) checkOnlineID(w http.ResponseWriter, r *http.Request, save bool) {
	if !parseWizardForm(w, r) {
		return
	}
	// The encoder uses field 0x31 (psHandle) with the account. prefix.
	values := append(r.PostForm["account.psHandle"], r.PostForm["psHandle"]...)
	if len(values) != 1 {
		writeRegistrationError(w)
		return
	}
	attempt := wizard.lockAttempt(w, r)
	if attempt == nil {
		return
	}
	defer attempt.Unlock()
	if attempt.submitted {
		writeRegistrationError(w)
		return
	}
	available, err := wizard.backend.OnlineIDAvailable(r.Context(), values[0])
	if err != nil {
		writeRegistrationError(w)
		return
	}
	if !available {
		writeNativeReply(w, []byte{0, 1, 0, 0})
		return
	}
	if save {
		attempt.onlineID = values[0]
	}
	writeNativeReply(w, make([]byte, 4))
}

func (wizard *registrationWizard) submit(w http.ResponseWriter, r *http.Request) {
	if !parseWizardForm(w, r) {
		return
	}
	// XMB may omit transactionId. Only the server-issued cookie binds the steps.
	if r.PostForm.Has("transactionId") {
		_, err := strconv.ParseUint(r.PostForm.Get("transactionId"), 10, 64)
		if err != nil || len(r.PostForm["transactionId"]) != 1 {
			writeRegistrationError(w)
			return
		}
	}
	attempt := wizard.lockAttempt(w, r)
	if attempt == nil {
		return
	}
	defer attempt.Unlock()
	if attempt.email == "" || attempt.onlineID == "" || attempt.displayName == "" ||
		attempt.steps != registrationNotice|registrationAddress|registrationOptIn {
		writeRegistrationError(w)
		return
	}
	if !attempt.committed {
		// Freeze inputs for retries even if PostgreSQL cannot report whether COMMIT succeeded.
		attempt.submitted = true
		err := wizard.backend.CreateAccount(r.Context(), attempt.id, attempt.email, attempt.onlineID, attempt.displayName, attempt.hash)
		if errors.Is(err, ErrNativeRegistrationConflict) {
			attempt.submitted = false
			writeNativeReply(w, []byte{0, 1, 0, 0})
			return
		}
		if err != nil {
			writeRegistrationError(w)
			return
		}
		attempt.committed = true
		attempt.hash = ""
	}
	id := TicketIdentity{AccountID: attempt.id, OnlineID: attempt.onlineID}
	writeNativeReply(w, registrationSubmitReply(wizard.signer, id))
}

func registrationSubmitReply(signer *NativeTicketSigner, id TicketIdentity) []byte {
	// RegCam 4.93 reads 44 fixed bytes, then searches for these three members.
	value := make([]byte, 44)
	copy(value[:8], accountHash(id.AccountID))
	value = appendNativeElement(value, 0x6a, nil)
	value = appendNativeElement(value, 0x5d, signer.bindingCredential(id))
	service := appendNativeElement(make([]byte, 24), 0x6e, nil)
	// RegCam 4.93 (0xdc5a8) requires the details list header even when empty.
	service = appendNativeList(service, 0x6d, 0, nil)
	value = appendNativeList(value, 0x6f, 1, appendNativeElement(nil, 0x6f, service))
	return appendNativeElement(make([]byte, 4), 0x70, value)
}

func parseWizardForm(w http.ResponseWriter, r *http.Request) bool {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeRegistrationError(w)
		return false
	}
	return true
}
