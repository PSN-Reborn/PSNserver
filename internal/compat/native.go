package compat

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

type NativeAuthenticator func(context.Context, string, string) (TicketIdentity, error)

var ErrNativeCredentials = errors.New("invalid native credentials")
var nativeServiceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,24}$`)

func RegisterNative(mux *http.ServeMux, signer *NativeTicketSigner, authenticate NativeAuthenticator) {
	mux.HandleFunc("POST /native/{service}/getCountries.action", serveCountries)
	mux.HandleFunc("POST /nav/auth", func(w http.ResponseWriter, r *http.Request) {
		serveNavAuth(w, r, signer, authenticate)
	})
	if signer != nil && authenticate != nil {
		for _, route := range []string{"/native/reg/bindAccount.action", "/native/reg/authenticate.action", "/native/cam/authenticate.action"} {
			mux.HandleFunc("POST "+route, func(w http.ResponseWriter, r *http.Request) {
				serveBindAccount(w, r, signer, authenticate, route != "/native/reg/bindAccount.action")
			})
		}
	}
}

func serveBindAccount(w http.ResponseWriter, r *http.Request, signer *NativeTicketSigner, authenticate NativeAuthenticator, accountManagement bool) {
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
	id, err := authenticate(r.Context(), r.PostForm.Get("username"), r.PostForm.Get("password"))
	if errors.Is(err, ErrNativeCredentials) {
		writeNativeReply(w, []byte{0, 0x14, 0, 0})
		return
	}
	if err != nil {
		http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
		return
	}
	value := make([]byte, 0x38)
	copy(value[:8], accountHash(id.AccountID))
	copy(value[8:25], id.OnlineID)
	copy(value[25:28], "us")
	copy(value[28:34], "en")
	value = appendNativeElement(value, 0x5d, signer.bindingCredential(id))
	reply := appendNativeElement(make([]byte, 4), 0x5e, value)
	if accountManagement {
		// Firmware requires settings and one service record even without billing.
		reply = appendNativeElement(reply, 0x5f, make([]byte, 0x3c))
		service := appendNativeList(make([]byte, 0x1e), 0x15, 0, nil)
		service = appendNativeElement(service, 0x7d, nil)
		service = appendNativeElement(service, 0x7e, nil)
		reply = appendNativeList(reply, 0x16, 1, appendNativeElement(nil, 0x16, service))
	}
	writeNativeReply(w, reply)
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
	id, err := authenticate(r.Context(), r.PostForm.Get("loginid"), r.PostForm.Get("password"))
	if errors.Is(err, ErrNativeCredentials) {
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
