package compat

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"time"
)

const (
	ticketEnvelopeSize = 272
	ticketDomain       = "psn-reborn-native-ticket-v1\x00"
)

var ErrInvalidTicket = errors.New("invalid native ticket")

type TicketIdentity struct {
	AccountID string `json:"account"`
	OnlineID  string `json:"online"`
	Epoch     int64  `json:"epoch"`
	Service   string `json:"service"`
	Issued    int64  `json:"iat"`
	Expires   int64  `json:"exp"`
}

type NativeTicketSigner struct{ key ed25519.PrivateKey }

func LoadNativeTicketSigner(path string) (*NativeTicketSigner, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("native ticket key must be PKCS8 PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ed, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("native ticket key must be Ed25519")
	}
	return &NativeTicketSigner{key: ed}, nil
}

func (s *NativeTicketSigner) issue(id TicketIdentity, now time.Time, ttl time.Duration) ([]byte, error) {
	id.Issued = now.UnixMilli()
	id.Expires = now.Add(ttl).UnixMilli()
	envelope, err := ticketEnvelope(id)
	if err != nil {
		return nil, err
	}
	claims, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	message := append([]byte(ticketDomain), envelope...)
	message = append(message, claims...)
	return appendNativeElement(envelope, 0x3012, append(claims, ed25519.Sign(s.key, message)...)), nil
}

func (s *NativeTicketSigner) Verify(raw []byte, now time.Time) (TicketIdentity, error) {
	var id TicketIdentity
	if len(raw) <= ticketEnvelopeSize+4+ed25519.SignatureSize || len(raw) > 0x800 {
		return id, ErrInvalidTicket
	}
	extension := raw[ticketEnvelopeSize:]
	if binary.BigEndian.Uint16(extension) != 0x3012 || int(binary.BigEndian.Uint16(extension[2:])) != len(extension)-4 {
		return id, ErrInvalidTicket
	}
	claimsEnd := len(raw) - ed25519.SignatureSize
	message := append([]byte(ticketDomain), raw[:ticketEnvelopeSize]...)
	message = append(message, raw[ticketEnvelopeSize+4:claimsEnd]...)
	if !ed25519.Verify(s.key.Public().(ed25519.PublicKey), message, raw[claimsEnd:]) ||
		json.Unmarshal(raw[ticketEnvelopeSize+4:claimsEnd], &id) != nil ||
		id.Issued > now.UnixMilli() || id.Expires <= now.UnixMilli() || id.Expires <= id.Issued ||
		id.AccountID == "" || id.OnlineID == "" || id.Service == clockServiceID {
		return TicketIdentity{}, ErrInvalidTicket
	}
	return id, nil
}

// VerifyProfileTicket extracts the signed ticket from XMB's profile buffer.
// Ignore buffer bytes after the signed extension, even when the buffer length varies.
func (s *NativeTicketSigner) VerifyProfileTicket(raw []byte, now time.Time) (TicketIdentity, error) {
	const headerEnd = ticketEnvelopeSize + 4
	if len(raw) >= headerEnd && len(raw) <= 0x800 && binary.BigEndian.Uint16(raw[ticketEnvelopeSize:]) == 0x3012 {
		end := headerEnd + int(binary.BigEndian.Uint16(raw[ticketEnvelopeSize+2:]))
		if end < len(raw) {
			raw = raw[:end]
		}
	}
	return s.Verify(raw, now)
}

func (s *NativeTicketSigner) bindingCredential(id TicketIdentity) []byte {
	mac := hmac.New(sha256.New, s.key.Seed())
	mac.Write([]byte("psn-reborn-native-binding-v1\x00" + id.AccountID))
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(id.Epoch)))
	return mac.Sum(nil)
}

func accountHash(id string) []byte {
	sum := sha256.Sum256([]byte(id))
	return sum[:8]
}
