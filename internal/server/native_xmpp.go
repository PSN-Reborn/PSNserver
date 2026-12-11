package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/realtime"
)

const (
	xmppStreams = "http://etherx.jabber.org/streams"
	xmppClient  = "jabber:client"
	xmppSASL    = "urn:ietf:params:xml:ns:xmpp-sasl"
	xmppBind    = "urn:ietf:params:xml:ns:xmpp-bind"
	xmppSession = "urn:ietf:params:xml:ns:xmpp-session"
	xmppRoster  = "jabber:iq:roster"
)

var xmppResource = regexp.MustCompile(`^[A-Za-z0-9_-]{1,4}$`)

func (s *server) startNativeXMPP(signer *compat.NativeTicketSigner) error {
	cert, err := tls.LoadX509KeyPair(s.cfg.TLSCertPath, s.cfg.TLSKeyPath)
	if err != nil {
		return fmt.Errorf("load native XMPP TLS certificate: %w", err)
	}
	listener, err := tls.Listen("tcp", s.cfg.NativeXMPPAddr, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		return fmt.Errorf("listen for native XMPP: %w", err)
	}
	stop := context.AfterFunc(s.shutdown, func() { _ = listener.Close() })
	go func() {
		defer stop()
		defer listener.Close()
		for {
			conn, err := listener.Accept()
			if err != nil {
				if s.shutdown.Err() == nil {
					s.logger.Error("native XMPP listener stopped", "error", err)
				}
				return
			}
			select {
			case s.socketSlots <- struct{}{}:
				go func() {
					defer func() { <-s.socketSlots }()
					s.serveNativeXMPP(conn, signer)
				}()
			default:
				_ = conn.Close()
			}
		}
	}()
	return nil
}

type nativeXMPPStanza struct {
	XMLName   xml.Name
	ID        string `xml:"id,attr"`
	Type      string `xml:"type,attr"`
	Mechanism string `xml:"mechanism,attr"`
	Text      string `xml:",chardata"`
	Bind      *struct {
		Resource string `xml:"resource"`
	} `xml:"urn:ietf:params:xml:ns:xmpp-bind bind"`
	Children []xmlNode `xml:",any"`
}

type xmlNode struct{ XMLName xml.Name }

func (stanza nativeXMPPStanza) has(namespace, name string) bool {
	for _, child := range stanza.Children {
		if child.XMLName == (xml.Name{Space: namespace, Local: name}) {
			return true
		}
	}
	return false
}

func xmppStreamStart(decoder *xml.Decoder) bool {
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		switch v := token.(type) {
		case xml.StartElement:
			return v.Name == (xml.Name{Space: xmppStreams, Local: "stream"})
		case xml.CharData:
			if strings.TrimSpace(string(v)) != "" {
				return false
			}
		case xml.ProcInst:
			if v.Target != "xml" {
				return false
			}
		default:
			return false
		}
	}
}

func (s *server) serveNativeXMPP(conn net.Conn, signer *compat.NativeTicketSigner) {
	defer conn.Close()
	stop := context.AfterFunc(s.shutdown, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	reader := bufio.NewReader(conn)
	limit := &io.LimitedReader{R: reader, N: 24 << 10}
	decoder := xml.NewDecoder(limit)
	const stream = `<stream:stream xmlns="jabber:client" xmlns:stream="http://etherx.jabber.org/streams" id="psn-reborn" version="1.0">`
	if !xmppStreamStart(decoder) || !sendXMPP(conn, stream+`<stream:features><mechanisms xmlns="`+xmppSASL+`"><mechanism>I5R-TICKET-AUTH</mechanism></mechanisms></stream:features>`) {
		return
	}
	var login nativeXMPPStanza
	if decoder.Decode(&login) != nil || login.XMLName != (xml.Name{Space: xmppSASL, Local: "auth"}) || login.Mechanism != "I5R-TICKET-AUTH" {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(login.Text), ""))
	id, verifyErr := verifyNativeXMBTicket(signer, raw)
	if err != nil || verifyErr != nil || !s.nativeXMPPAccountActive(id) {
		sendXMPP(conn, `<failure xmlns="`+xmppSASL+`"><not-authorized/></failure>`)
		return
	}
	if !sendXMPP(conn, `<success xmlns="`+xmppSASL+`"/>`) {
		return
	}
	limit.N = 24 << 10
	decoder = xml.NewDecoder(limit)
	if !xmppStreamStart(decoder) || !sendXMPP(conn, stream+`<stream:features><bind xmlns="`+xmppBind+`"/><session xmlns="`+xmppSession+`"/></stream:features>`) {
		return
	}
	// Periodic revalidation closes idle streams on moderation or credential changes.
	ctx, cancel := context.WithCancel(s.shutdown)
	defer cancel()
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.nativeXMPPAccountActive(id) || !sendXMPP(conn, "\n") {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	var jid string
	var presence *realtime.Client
	defer func() {
		if presence != nil {
			s.hub.Disconnect(presence)
		}
	}()
	for {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
		limit.N = 24 << 10
		var stanza nativeXMPPStanza
		if decoder.Decode(&stanza) != nil || stanza.XMLName.Space != xmppClient || !s.nativeXMPPAccountActive(id) {
			return
		}
		switch {
		case stanza.XMLName.Local == "iq":
			if !s.nativeXMPPIQ(conn, stanza, id, &jid) {
				return
			}
		case jid != "" && stanza.XMLName.Local == "presence" && stanza.Type == "" && presence == nil:
			presence = s.hub.Connect(id.AccountID)
			if presence == nil {
				return
			}
			go drainNativePresence(ctx, presence)
		case stanza.XMLName.Local == "presence" && stanza.Type == "unavailable" && presence != nil:
			s.hub.Disconnect(presence)
			presence = nil
		}
	}
}

func drainNativePresence(ctx context.Context, client *realtime.Client) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-client.Done():
			return
		case <-client.Events():
		}
	}
}

func (s *server) nativeXMPPAccountActive(id compat.TicketIdentity) bool {
	if time.Now().UnixMilli() >= id.Expires {
		return false
	}
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	var active bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1 AND account_epoch=$2 AND online_id=$3 AND status='active')`, id.AccountID, id.Epoch, id.OnlineID).Scan(&active)
	return err == nil && active
}

func (s *server) nativeXMPPIQ(conn net.Conn, stanza nativeXMPPStanza, id compat.TicketIdentity, jid *string) bool {
	if len(stanza.ID) > 256 {
		return false
	}
	if stanza.Type == "result" || stanza.Type == "error" {
		return true
	}
	var payload string
	switch {
	case *jid == "" && stanza.Type == "set" && stanza.Bind != nil:
		resource := "ps3"
		if stanza.Bind.Resource != "" {
			resource = stanza.Bind.Resource
		}
		if !xmppResource.MatchString(resource) {
			return false
		}
		*jid = id.OnlineID + "@us.np.np.playstation.net/" + resource
		payload = `<bind xmlns="` + xmppBind + `"><jid>` + *jid + `</jid></bind>`
	case *jid != "" && stanza.Type == "set" && stanza.has(xmppSession, "session"):
	case *jid != "" && stanza.Type == "get" && stanza.has("urn:xmpp:ping", "ping"):
	case *jid != "" && stanza.Type == "get" && stanza.has(xmppRoster, "query"):
		var ok bool
		payload, ok = s.nativeXMPPRoster(id)
		if !ok {
			return false
		}
	default:
		return sendXMPP(conn, `<iq type="error" id="`+xmppEscape(stanza.ID)+`"><error type="cancel"><service-unavailable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`)
	}
	return sendXMPP(conn, `<iq type="result" id="`+xmppEscape(stanza.ID)+`">`+payload+`</iq>`)
}

func (s *server) nativeXMPPRoster(id compat.TicketIdentity) (string, bool) {
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT u.online_id FROM friendships f JOIN users u ON u.id=f.friend_id JOIN profiles p ON p.user_id=u.id
		WHERE f.user_id=$1 AND u.status='active' AND p.privacy<>'private' AND NOT EXISTS (
			SELECT 1 FROM blocked_users b WHERE (b.blocker_id=$1 AND b.blocked_id=u.id) OR (b.blocker_id=u.id AND b.blocked_id=$1)
		) ORDER BY u.online_id LIMIT 1000`, id.AccountID)
	if err != nil {
		return "", false
	}
	defer rows.Close()
	var reply strings.Builder
	reply.WriteString(`<query xmlns="` + xmppRoster + `">`)
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil {
			return "", false
		}
		reply.WriteString(`<item jid="` + xmppEscape(name) + `@us.np.np.playstation.net" subscription="both"/>`)
	}
	reply.WriteString(`</query>`)
	return reply.String(), rows.Err() == nil
}

func sendXMPP(conn net.Conn, value string) bool {
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := io.WriteString(conn, value)
	return err == nil
}

func xmppEscape(value string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(value))
	return escaped.String()
}
