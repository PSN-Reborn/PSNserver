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

func TestVerifyProfileTicketWithTrailingBuffer(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer := &NativeTicketSigner{key: key}
	issued := time.Unix(1700000000, 0)
	const ttl = time.Minute
	for _, onlineID := range []string{"PlayerA", "PlayerAB"} {
		id := TicketIdentity{AccountID: "test-account", OnlineID: onlineID, Service: "IV0001-NPXS01001_00"}
		ticket, err := signer.issue(id, issued, ttl)
		if err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{len(ticket), 634, 635, 636, 640} {
			buffer := make([]byte, size)
			copy(buffer, ticket)
			for i := len(ticket); i < len(buffer); i++ {
				buffer[i] = 0xa5
			}
			got, err := signer.VerifyProfileTicket(buffer, issued)
			if err != nil || got.OnlineID != onlineID {
				t.Fatalf("profile ticket for %s in %d-byte buffer: %q, %v", onlineID, size, got.OnlineID, err)
			}
			if _, err := signer.VerifyProfileTicket(buffer, issued.Add(ttl)); !errors.Is(err, ErrInvalidTicket) {
				t.Fatalf("expired profile ticket in %d-byte buffer: %v", size, err)
			}
			buffer[len(ticket)-1] ^= 1
			if _, err := signer.VerifyProfileTicket(buffer, issued); !errors.Is(err, ErrInvalidTicket) {
				t.Fatalf("tampered profile ticket in %d-byte buffer: %v", size, err)
			}
		}
	}
}
