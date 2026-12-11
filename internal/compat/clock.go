package compat

import (
	"crypto/rand"
	"encoding/binary"
	"net/http"
	"strconv"
	"time"
)

const clockServiceID = "SCEI-0"

// serveClockAuth returns server time in the PS3 v4.0 envelope, without
// account identity or an authentication extension.
func serveClockAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil || r.PostForm.Get("type") != "0" || r.PostForm.Get("serviceid") != clockServiceID {
		w.Header().Set("Content-Type", "application/x-i-5-ticket")
		w.Header().Set("X-I-5-Status", "NG; reason=01")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return
	}
	ticket, err := clockTicket(time.Now())
	if err != nil {
		http.Error(w, "clock ticket generation failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/x-i-5-ticket")
	w.Header().Set("X-I-5-Status", "OK")
	w.Header().Set("X-I-5-Version", "4.0")
	w.Header().Set("Content-Length", strconv.Itoa(len(ticket)))
	_, _ = w.Write(ticket)
}

func clockTicket(now time.Time) ([]byte, error) {
	var nonce [20]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	var service [24]byte
	copy(service[:], clockServiceID)

	body := appendNativeElement(nil, 8, nonce[:])
	body = appendNativeElement(body, 1, make([]byte, 4))
	body = appendNativeElement(body, 7, binary.BigEndian.AppendUint64(nil, uint64(now.UnixMilli())))
	body = appendNativeElement(body, 7, binary.BigEndian.AppendUint64(nil, uint64(now.Add(time.Hour).UnixMilli())))
	// Clock synchronization has no account ID or Online ID.
	body = appendNativeElement(body, 2, make([]byte, 8))
	body = appendNativeElement(body, 4, make([]byte, 32))
	body = appendNativeElement(body, 8, []byte{'u', 's', 0, 1})
	body = appendNativeElement(body, 4, []byte{'u', 'n', 0, 0})
	body = appendNativeElement(body, 8, service[:])
	body = appendNativeElement(body, 0x3011, make([]byte, 4))
	body = appendNativeElement(body, 1, make([]byte, 4))
	body = appendNativeElement(body, 7, make([]byte, 8))

	ticket := appendTicketContainer([]byte{0x40, 0, 0, 0}, 0x3000, body)
	ticket = appendTicketContainer(ticket, 0x3010, nil)
	ticket = appendNativeElement(ticket, 8, make([]byte, 8))
	return appendNativeElement(ticket, 8, make([]byte, 64)), nil
}

func appendTicketContainer(dst []byte, tag uint16, value []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, tag)
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(value)))
	return append(dst, value...)
}
