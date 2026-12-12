package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/realtime"
	"github.com/jackc/pgx/v5"
)

const (
	xmppStreams = "http://etherx.jabber.org/streams"
	xmppClient  = "jabber:client"
	xmppSASL    = "urn:ietf:params:xml:ns:xmpp-sasl"
	xmppBind    = "urn:ietf:params:xml:ns:xmpp-bind"
	xmppSession = "urn:ietf:params:xml:ns:xmpp-session"
	xmppRoster  = "jabber:iq:roster"
	xmppStored  = "http://playstation.net/np/rt/stored"
)

var xmppResource = regexp.MustCompile(`^[A-Za-z0-9_-]{1,4}$`)

func (s *server) startNativeXMPP(signer *compat.NativeTicketSigner) error {
	cert, err := tls.LoadX509KeyPair(s.cfg.TLSCertPath, s.cfg.TLSKeyPath)
	if err != nil {
		return fmt.Errorf("load native XMPP TLS certificate: %w", err)
	}
	listener, err := tls.Listen("tcp", s.cfg.NativeXMPPAddr, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
			tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
			tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
			// VSH 4.93 offers only RSA key exchange on this port.
			tls.TLS_RSA_WITH_AES_128_CBC_SHA,
		},
	})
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
	To        string `xml:"to,attr"`
	Subject   string `xml:"subject"`
	Body      string `xml:"body"`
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
	conn = &nativeXMPPConn{Conn: conn}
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
	var presenceMu sync.Mutex
	var presence *realtime.Client
	var bound, fetching atomic.Bool
	var deliveryMu sync.Mutex
	defer func() {
		presenceMu.Lock()
		defer presenceMu.Unlock()
		if presence != nil {
			s.hub.Disconnect(presence)
		}
	}()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		var previous map[string]bool
		var requests map[string]string
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.nativeXMPPAccountActive(id) || !sendXMPP(conn, "\n") {
					_ = conn.Close()
					return
				}
				if bound.Load() {
					var ok bool
					requests, ok = s.nativePendingFriends(conn, id, requests)
					if !ok {
						_ = conn.Close()
						return
					}
				}
				if fetching.Load() {
					deliveryMu.Lock()
					ok := s.nativeFetchMessages(conn, id)
					deliveryMu.Unlock()
					if !ok {
						_ = conn.Close()
						return
					}
				}
				presenceMu.Lock()
				available := presence != nil
				presenceMu.Unlock()
				if !available {
					previous = nil
					continue
				}
				var ok bool
				previous, ok = s.nativeXMPPPeerPresence(conn, id, previous)
				if !ok {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	var jid string
	for {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
		limit.N = 24 << 10
		var stanza nativeXMPPStanza
		if decoder.Decode(&stanza) != nil || stanza.XMLName.Space != xmppClient || !s.nativeXMPPAccountActive(id) {
			return
		}
		switch stanza.XMLName.Local {
		case "iq":
			deliveryMu.Lock()
			ok := s.nativeXMPPIQ(conn, stanza, id, &jid)
			if ok && jid != "" && stanza.has(xmppStored, "fetch") && (stanza.Type == "get" || stanza.Type == "set") {
				fetching.Store(true)
			}
			deliveryMu.Unlock()
			if !ok {
				return
			}
			bound.Store(jid != "")
		case "message":
			if jid == "" || !s.nativeXMPPMessage(conn, stanza, id) {
				return
			}
		case "presence":
			if jid == "" {
				continue
			}
			if stanza.To != "" {
				if !s.nativeFriendPresence(conn, stanza, id) {
					return
				}
				continue
			}
			presenceMu.Lock()
			switch {
			case stanza.Type == "" && presence == nil:
				presence = s.hub.Connect(id.AccountID)
				if presence != nil {
					go drainNativeEvents(conn, presence)
				}
			case stanza.Type == "unavailable" && presence != nil:
				s.hub.Disconnect(presence)
				presence = nil
			}
			presenceMu.Unlock()
		}
	}
}

func drainNativeEvents(conn net.Conn, client *realtime.Client) {
	for {
		select {
		case <-client.Done():
			return
		case <-client.Events():
			// Presence is projected from the current graph on the stream ticker.
		}
	}
}

func (s *server) nativeXMPPPeerPresence(conn net.Conn, id compat.TicketIdentity, previous map[string]bool) (map[string]bool, bool) {
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT u.online_id,u.id FROM friendships f JOIN users u ON u.id=f.friend_id JOIN profiles p ON p.user_id=u.id
		WHERE f.user_id=$1 AND u.status='active' AND p.privacy<>'private' AND NOT EXISTS (
			SELECT 1 FROM blocked_users b WHERE (b.blocker_id=$1 AND b.blocked_id=u.id) OR (b.blocker_id=u.id AND b.blocked_id=$1)
		) ORDER BY u.online_id LIMIT 1000`, id.AccountID)
	if err != nil {
		return previous, false
	}
	defer rows.Close()
	current := make(map[string]bool)
	for rows.Next() {
		var onlineID, accountID string
		if err := rows.Scan(&onlineID, &accountID); err != nil {
			return previous, false
		}
		current[onlineID] = s.hub.Online(accountID)
	}
	if rows.Err() != nil {
		return previous, false
	}
	for name, online := range current {
		if online && !previous[name] && !sendXMPP(conn, `<presence from="`+xmppEscape(name)+`@us.np.np.playstation.net/ps3"/>`) {
			return previous, false
		}
	}
	for name, online := range previous {
		if online && !current[name] && !sendXMPP(conn, `<presence from="`+xmppEscape(name)+`@us.np.np.playstation.net/ps3" type="unavailable"/>`) {
			return previous, false
		}
	}
	return current, true
}

func (s *server) nativeXMPPMessage(conn net.Conn, stanza nativeXMPPStanza, id compat.TicketIdentity) bool {
	if stanza.Type == "error" {
		return true
	}
	if len(stanza.ID) > 256 {
		return false
	}
	address, _, _ := strings.Cut(stanza.To, "/")
	target, domain, _ := strings.Cut(address, "@")
	body := strings.TrimSpace(stanza.Body)
	if subject := strings.TrimSpace(stanza.Subject); subject != "" {
		body = strings.TrimSpace(subject + "\n" + body)
	}
	if (stanza.Type != "" && stanza.Type != "chat") || !onlineIDPattern.MatchString(target) || !nativeProfileDomain.MatchString(domain) || body == "" || len(body) > 4096 {
		return nativeMessageError(conn, stanza.ID, "modify", "bad-request")
	}
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	var recipient string
	err := s.db.QueryRow(ctx, `SELECT id FROM users WHERE online_id_normalized=$1 AND status='active'`, strings.ToLower(target)).Scan(&recipient)
	if errors.Is(err, pgx.ErrNoRows) || recipient == id.AccountID {
		return nativeMessageError(conn, stanza.ID, "cancel", "not-acceptable")
	}
	if err != nil {
		return nativeMessageError(conn, stanza.ID, "wait", "internal-server-error")
	}
	var key [16]byte
	if stanza.ID == "" {
		if _, err := rand.Read(key[:]); err != nil {
			return nativeMessageError(conn, stanza.ID, "wait", "internal-server-error")
		}
		key[6] = key[6]&0x0f | 0x40
	} else {
		digest := sha256.Sum256([]byte("psn-reborn-xmpp\x00" + recipient + "\x00" + stanza.ID + "\x00" + body))
		copy(key[:], digest[:])
		key[6] = key[6]&0x0f | 0x80
	}
	key[8] = key[8]&0x3f | 0x80
	clientID := fmt.Sprintf("%x-%x-%x-%x-%x", key[:4], key[4:6], key[6:8], key[8:10], key[10:])
	_, _, err = s.storeMessage(ctx, id.AccountID, recipient, clientID, body, &id.Epoch)
	switch {
	case errors.Is(err, errMessageForbidden):
		return nativeMessageError(conn, stanza.ID, "cancel", "not-acceptable")
	case err != nil:
		return nativeMessageError(conn, stanza.ID, "wait", "internal-server-error")
	default:
		return true
	}
}

func nativeMessageError(conn net.Conn, id, kind, condition string) bool {
	return sendXMPP(conn, `<message type="error" id="`+xmppEscape(id)+`"><error type="`+kind+`"><`+condition+` xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></message>`)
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
	case *jid != "" && (stanza.Type == "get" || stanza.Type == "set") && stanza.has(xmppStored, "fetch"):
		return sendXMPP(conn, `<iq type="result" id="`+xmppEscape(stanza.ID)+`"><fetch xmlns="`+xmppStored+`"/></iq>`) && s.nativeFetchMessages(conn, id)
	default:
		return sendXMPP(conn, `<iq type="error" id="`+xmppEscape(stanza.ID)+`"><error type="cancel"><service-unavailable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`)
	}
	return sendXMPP(conn, `<iq type="result" id="`+xmppEscape(stanza.ID)+`">`+payload+`</iq>`)
}

func (s *server) nativeFetchMessages(conn net.Conn, id compat.TicketIdentity) bool {
	ctx, cancel := context.WithTimeout(s.shutdown, 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT m.id,u.online_id,m.body,m.created_at
		FROM messages m JOIN users u ON u.id=m.sender_id
		JOIN users recipient ON recipient.id=m.recipient_id
		JOIN friendships f ON f.user_id=m.recipient_id AND f.friend_id=m.sender_id
		WHERE m.recipient_id=$1 AND recipient.status='active' AND recipient.account_epoch=$2
		AND u.status='active' AND m.created_at > now()-interval '30 days'
		AND NOT EXISTS (SELECT 1 FROM blocked_users b WHERE (b.blocker_id=$1 AND b.blocked_id=u.id) OR (b.blocker_id=u.id AND b.blocked_id=$1))
		AND NOT EXISTS (SELECT 1 FROM native_message_delivery d WHERE d.message_id=m.id)
		ORDER BY m.id LIMIT 100`, id.AccountID, id.Epoch)
	if err != nil {
		return false
	}
	type pendingMessage struct {
		id           int64
		sender, body string
		created      time.Time
	}
	pending, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pendingMessage, error) {
		var item pendingMessage
		err := row.Scan(&item.id, &item.sender, &item.body, &item.created)
		return item, err
	})
	if err != nil {
		return false
	}
	for _, item := range pending {
		messageID := strconv.FormatInt(item.id, 10)
		stamp := item.created.UTC().Format(time.RFC3339)
		expiry := item.created.UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339)
		if !sendXMPP(conn, `<message type="chat" from="`+xmppEscape(item.sender)+`@us.np.np.playstation.net/ps3" id="chat-`+messageID+`"><body>`+xmppEscape(item.body)+`</body><x xmlns="`+xmppStored+`" id="`+messageID+`" stamp="`+stamp+`" expire="`+expiry+`" delay="1"/></message>`) {
			return false
		}
		if _, err := s.db.Exec(ctx, `INSERT INTO native_message_delivery(message_id) VALUES($1) ON CONFLICT DO NOTHING`, item.id); err != nil {
			return false
		}
	}
	return true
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

type nativeXMPPConn struct {
	net.Conn
	writeMu sync.Mutex
}

func sendXMPP(conn net.Conn, value string) bool {
	if stream, ok := conn.(*nativeXMPPConn); ok {
		stream.writeMu.Lock()
		defer stream.writeMu.Unlock()
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := io.WriteString(conn, value)
	return err == nil
}

func xmppEscape(value string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(value))
	return escaped.String()
}
