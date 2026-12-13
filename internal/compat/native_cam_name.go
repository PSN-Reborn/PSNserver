package compat

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

type NativeName struct {
	First string
	Last  string
}

// NativeAccountName reads the private name or replaces both fields for an active CAM account.
type NativeAccountName func(ctx context.Context, accountID string, epoch int64, update *NativeName) (NativeName, error)

func (cam *nativeAccountManagement) name(accountName NativeAccountName, update bool) http.HandlerFunc {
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
		var requested *NativeName
		if update {
			first := r.PostForm["account.firstName"]
			last := r.PostForm["account.lastName"]
			if len(first) != 1 || len(last) != 1 || !validNativeName(first[0]) || !validNativeName(last[0]) {
				writeNativeReply(w, []byte{0, 0x46, 0, 0})
				return
			}
			requested = &NativeName{First: strings.TrimSpace(first[0]), Last: strings.TrimSpace(last[0])}
		}
		name, err := accountName(r.Context(), session.accountID, session.epoch, requested)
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
			// RegCam's 0x67 decoder reads two NUL-terminated 33-byte fields.
			payload := make([]byte, 0x46)
			copy(payload[4:0x24], name.First)
			copy(payload[0x25:0x45], name.Last)
			// RegCam searches inside 0x67 for both optional pronunciation
			// strings. A zero-length element represents an absent string.
			payload = appendNativeElement(payload, 0x65, nil)
			payload = appendNativeElement(payload, 0x66, nil)
			reply = appendNativeElement(reply, 0x67, payload)
		}
		writeNativeReply(w, reply)
	}
}

func validNativeName(value string) bool {
	trimmed := strings.TrimSpace(value)
	return len(trimmed) > 0 && len(trimmed) <= 32 && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) == -1
}
