package server

import (
	"context"
	"io"
	"net"
	"testing"
)

func TestMatchingKeepaliveProbe(t *testing.T) {
	for _, reply := range []byte{0, 1} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var b [1]byte
			if _, err = io.ReadFull(conn, b[:]); err == nil && b[0] == 0 {
				conn.Write([]byte{reply})
			}
		}()
		got := probeMatching(context.Background(), listener.Addr().String())
		listener.Close()
		<-done
		want := "keepalive_verified_auth_and_rooms_not_tested"
		if reply != 0 {
			want = "unexpected_keepalive_response"
		}
		if got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
	if got := probeMatching(context.Background(), "example.com:3480"); got != "invalid_loopback_configuration" {
		t.Fatal(got)
	}
	if got := probeMatching(context.Background(), ""); got != "not_configured" {
		t.Fatal(got)
	}
}
