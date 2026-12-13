package compat

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

type NativeAddress struct {
	Lines    [3]string
	City     string
	Province string
	Postal   string
}

// NativeAccountAddress reads or replaces a private address for an active CAM account.
type NativeAccountAddress func(ctx context.Context, accountID string, epoch int64, update *NativeAddress) (NativeAddress, error)

func (cam *nativeAccountManagement) address(accountAddress NativeAccountAddress, update bool) http.HandlerFunc {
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
		var requested *NativeAddress
		if update {
			requested = &NativeAddress{}
			fields := [...]struct {
				key      string
				target   *string
				required bool
			}{
				{"address.1", &requested.Lines[0], true},
				{"address.2", &requested.Lines[1], false},
				{"address.3", &requested.Lines[2], false},
				{"address.city", &requested.City, true},
				{"address.province", &requested.Province, true},
				{"address.postalCode", &requested.Postal, true},
			}
			for _, field := range fields {
				values := r.PostForm[field.key]
				value := strings.TrimSpace(r.PostForm.Get(field.key))
				if len(values) > 1 || (field.required && value == "") || len(value) > 256 ||
					!utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
					writeNativeReply(w, []byte{0, 0x46, 0, 0})
					return
				}
				*field.target = value
			}
		}
		address, err := accountAddress(r.Context(), session.accountID, session.epoch, requested)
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
			// RegCam 4.93's residential-address decoder (0xDB818) searches
			// the response for six strings in this order. Include empty tags
			// for blank fields so existing accounts can open the form.
			values := [...]string{address.Lines[0], address.Lines[1], address.Lines[2], address.City, address.Province, address.Postal}
			for i, tag := range [...]uint16{0x4f, 0x50, 0x51, 0x52, 0x36, 0x54} {
				var payload []byte
				if values[i] != "" {
					payload = append([]byte(values[i]), 0)
				}
				reply = appendNativeElement(reply, tag, payload)
			}
		}
		writeNativeReply(w, reply)
	}
}
