package server

import (
	"context"
	"io"
	"net"
	"strconv"
	"time"
)

// Plain Matching2 keepalive is read-only and requires no game ticket. Only a
// literal loopback endpoint supplied by the operator is eligible for this probe.
func probeMatching(ctx context.Context, address string) string {
	if address == "" {
		return "not_configured"
	}
	host, port, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	number, portErr := strconv.Atoi(port)
	if err != nil || ip == nil || !ip.IsLoopback() || portErr != nil || number < 1 || number > 65535 {
		return "invalid_loopback_configuration"
	}
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return "connection_failed"
	}
	defer conn.Close()
	deadline := time.Now().Add(time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	conn.SetDeadline(deadline)
	if _, err = conn.Write([]byte{0}); err != nil {
		return "keepalive_write_failed"
	}
	var reply [1]byte
	if _, err = io.ReadFull(conn, reply[:]); err != nil {
		return "keepalive_response_missing"
	}
	if reply[0] != 0 {
		return "unexpected_keepalive_response"
	}
	return "keepalive_verified_auth_and_rooms_not_tested"
}
