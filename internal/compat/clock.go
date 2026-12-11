package compat

import (
	"crypto/rand"
	"encoding/binary"
	"time"
)

const clockServiceID = "SCEI-0"

func ticketEnvelope(id TicketIdentity) ([]byte, error) {
	var nonce [20]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	var service [24]byte
	copy(service[:], id.Service)
	var onlineID [32]byte
	copy(onlineID[:], id.OnlineID)
	var accountID [8]byte
	if id.AccountID != "" {
		copy(accountID[:], accountHash(id.AccountID))
	}

	body := appendNativeElement(nil, 8, nonce[:])
	body = appendNativeElement(body, 1, make([]byte, 4))
	body = appendNativeElement(body, 7, binary.BigEndian.AppendUint64(nil, uint64(id.Issued)))
	body = appendNativeElement(body, 7, binary.BigEndian.AppendUint64(nil, uint64(id.Expires)))
	body = appendNativeElement(body, 2, accountID[:])
	body = appendNativeElement(body, 4, onlineID[:])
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

// Clock synchronization has no user identity or signed extension.
func clockTicket(now time.Time) ([]byte, error) {
	return ticketEnvelope(TicketIdentity{Service: clockServiceID, Issued: now.UnixMilli(), Expires: now.Add(time.Hour).UnixMilli()})
}

func appendTicketContainer(dst []byte, tag uint16, value []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, tag)
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(value)))
	return append(dst, value...)
}
