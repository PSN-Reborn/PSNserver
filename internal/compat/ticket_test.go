package compat

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"
)

func TestNativeTicketVerifyExpiration(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer := &NativeTicketSigner{key: key}
	issued := time.Unix(1700000000, 0)
	const ttl = time.Minute
	ticket, err := signer.issue(TicketIdentity{
		AccountID: "test-account",
		OnlineID:  "TestPlayer",
		Service:   "NPWR05636_00",
	}, issued, ttl)
	if err != nil {
		t.Fatal(err)
	}
	expires := issued.Add(ttl)
	if _, err := signer.Verify(ticket, expires.Add(-time.Millisecond)); err != nil {
		t.Fatalf("verify one millisecond before expiration: %v", err)
	}
	if _, err := signer.Verify(ticket, expires); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("verify at expiration: got %v, want %v", err, ErrInvalidTicket)
	}
}
