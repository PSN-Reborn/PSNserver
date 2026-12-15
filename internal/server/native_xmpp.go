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
	xmppStreams    = "http://etherx.jabber.org/streams"
	xmppClient     = "jabber:client"
	xmppSASL       = "urn:ietf:params:xml:ns:xmpp-sasl"
	xmppBind       = "urn:ietf:params:xml:ns:xmpp-bind"
	xmppSession    = "urn:ietf:params:xml:ns:xmpp-session"
	xmppRoster     = "jabber:iq:roster"
	xmppStored     = "http://playstation.net/np/rt/stored"
	xmppRoomCreate = "http://playstation.net/np/rt/lobby#roomcreate"
	xmppRoomDomain = "rooms.us.np.np.playstation.net"
	xmppRoomJoin   = "http://playstation.net/np/rt/joinroom"
	xmppMUC        = "http://jabber.org/protocol/muc"
	xmppMUCUser    = xmppMUC + "#user"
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
					tlsConn := conn.(*tls.Conn)
					ctx, cancel := context.WithTimeout(s.shutdown, 10*time.Second)
					err := tlsConn.HandshakeContext(ctx)
					cancel()
					if err != nil {
						_ = tlsConn.Close()
						s.logger.Info("native XMPP TLS failed", "error", err)
						return
					}
					state := tlsConn.ConnectionState()
					s.logger.Info("native XMPP TLS established", "cipher", tls.CipherSuiteName(state.CipherSuite))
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
	XMLName       xml.Name
	ID            string               `xml:"id,attr"`
	Type          string               `xml:"type,attr"`
	Mechanism     string               `xml:"mechanism,attr"`
	Text          string               `xml:",chardata"`
	To            string               `xml:"to,attr"`
	Subject       string               `xml:"subject"`
	Body          string               `xml:"body"`
	Game          *nativeGamePresence  `xml:"http://playstation.net/np/rt/presence x"`
	InviteContent *nativeInviteContent `xml:"http://playstation.net/np/rt/content x"`
	InviteKind    *nativeInviteKind    `xml:"http://playstation.net/np/rt/message x"`
	RoomInvite    *struct {
		Invite *struct {
			To string `xml:"to,attr"`
		} `xml:"http://jabber.org/protocol/muc#user invite"`
	} `xml:"http://jabber.org/protocol/muc#user x"`
	Bind *struct {
		Resource string `xml:"resource"`
	} `xml:"urn:ietf:params:xml:ns:xmpp-bind bind"`
	Privacy     *nativePrivacyQuery `xml:"jabber:iq:privacy query"`
	SonyPrivacy *nativePrivacyQuery `xml:"http://playstation.net/np/rt/iq/privacy query"`
	Roster      *struct {
		Items []struct {
			JID          string `xml:"jid,attr"`
			Subscription string `xml:"subscription,attr"`
		} `xml:"item"`
	} `xml:"jabber:iq:roster query"`
	Children     []xmlNode `xml:",any"`
	StoredDelete *struct {
		Items []struct {
			ID string `xml:"id,attr"`
		} `xml:"item"`
	} `xml:"http://playstation.net/np/rt/stored delete"`
}

type xmlNode struct {
	XMLName  xml.Name
	Children []struct{ XMLName xml.Name } `xml:",any"`
}

type nativeRoomReservation struct {
	requestID string
	jid       string
}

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
		s.logger.Info("native XMPP stopped", "stage", "initial stream")
		return
	}
	var login nativeXMPPStanza
	if decoder.Decode(&login) != nil || login.XMLName != (xml.Name{Space: xmppSASL, Local: "auth"}) || login.Mechanism != "I5R-TICKET-AUTH" {
		s.logger.Info("native XMPP stopped", "stage", "SASL request")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(login.Text), ""))
	id, verifyErr := verifyNativeXMBTicket(signer, raw)
	if err != nil || verifyErr != nil || !s.nativeXMPPAccountActive(id) {
		s.logger.Info("native XMPP stopped", "stage", "ticket verification", "decoded_bytes", len(raw), "base64_valid", err == nil, "ticket_valid", verifyErr == nil)
		sendXMPP(conn, `<failure xmlns="`+xmppSASL+`"><not-authorized/></failure>`)
		return
	}
	if !sendXMPP(conn, `<success xmlns="`+xmppSASL+`"/>`) {
		return
	}
	limit.N = 24 << 10
	decoder = xml.NewDecoder(limit)
	if !xmppStreamStart(decoder) || !sendXMPP(conn, stream+`<stream:features><bind xmlns="`+xmppBind+`"/><session xmlns="`+xmppSession+`"/></stream:features>`) {
		s.logger.Info("native XMPP stopped", "stage", "post-auth stream")
		return
	}
	// Periodic revalidation closes idle streams on moderation or credential changes.
	ctx, cancel := context.WithCancel(s.shutdown)
	defer cancel()
	var presenceMu sync.Mutex
	var presence *realtime.Client
	var bound, fetching atomic.Bool
	var deliveryMu sync.Mutex
	var roster map[string]string
	sentMessages := make(map[int64]struct{})
	events := s.nativeEvents.Connect(id.AccountID)
	if events == nil {
		return
	}
	defer s.nativeEvents.Disconnect(events)
	defer func() {
		s.nativeGames.clear(id.AccountID, conn)
		presenceMu.Lock()
		client := presence
		presence = nil
		presenceMu.Unlock()
		if client != nil {
			s.hub.Disconnect(client)
			s.nativePresenceChanged(id.AccountID, true)
		}
	}()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		var previous map[string]nativePeerPresence
		var requests map[string]string
		for {
			refreshSocial, refreshMessages := false, false
			select {
			case <-ctx.Done():
				return
			case <-events.Done():
				_ = conn.Close()
				return
			case event := <-events.Events():
				refreshSocial = event.Type == "social.changed"
				refreshMessages = event.Type == "message.received"
				if !s.nativeXMPPAccountActive(id) {
					_ = conn.Close()
					return
				}
				if push, ok := event.Data.(nativePrivacyPush); ok && push.source != conn && bound.Load() && !sendXMPP(conn, push.stanza) {
					_ = conn.Close()
					return
				}
			case <-ticker.C:
				if !s.nativeXMPPAccountActive(id) || !sendXMPP(conn, "\n") {
					_ = conn.Close()
					return
				}
				refreshSocial, refreshMessages = true, true
			}
			if refreshSocial && bound.Load() {
				deliveryMu.Lock()
				ok := true
				if roster != nil {
					roster, ok = s.nativeRosterUpdates(conn, id, roster)
				}
				deliveryMu.Unlock()
				if ok {
					requests, ok = s.nativePendingFriends(conn, id, requests)
				}
				if !ok {
					_ = conn.Close()
					return
				}
			}
			if refreshMessages {
				deliveryMu.Lock()
				ok := !fetching.Load() || s.nativeFetchMessages(conn, id, sentMessages)
				deliveryMu.Unlock()
				if !ok {
					_ = conn.Close()
					return
				}
			}
			if refreshSocial {
				presenceMu.Lock()
				available := presence != nil
				presenceMu.Unlock()
				if available {
					var ok bool
					previous, ok = s.nativeXMPPPeerPresence(conn, id, previous)
					if !ok {
						_ = conn.Close()
						return
					}
				} else {
					previous = nil
				}
			}
		}
	}()
	var jid string
	var pendingRoom nativeRoomReservation
	peer := &nativeRoomPeer{conn: conn, identity: id}
	defer s.nativeRooms.disconnect(peer)
	for {
		if jid == "" {
			_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		}
		limit.N = 24 << 10
		var stanza nativeXMPPStanza
		if err := decoder.Decode(&stanza); err != nil || stanza.XMLName.Space != xmppClient || !s.nativeXMPPAccountActive(id) || (jid == "" && time.Now().UnixMilli() >= id.Expires) {
			s.logger.Info("native XMPP stopped", "stage", "client stanza", "bound", bound.Load(), "read_failed", err != nil)
			return
		}
		switch stanza.XMLName.Local {
		case "iq":
			if stanza.Roster != nil && stanza.Type == "set" {
				for _, item := range stanza.Roster.Items {
					s.logger.Info("native XMPP roster item", "subscription", item.Subscription)
				}
			}
			for _, child := range stanza.Children {
				s.logger.Info("native XMPP IQ", "type", stanza.Type, "namespace", child.XMLName.Space, "element", child.XMLName.Local)
			}
			deliveryMu.Lock()
			ok := s.nativeXMPPIQ(conn, stanza, id, &jid, &roster, &pendingRoom)
			if ok && jid != "" && stanza.has(xmppStored, "fetch") && (stanza.Type == "get" || stanza.Type == "set") {
				fetching.Store(true)
				// XMB can reuse its cached roster and skip the initial roster IQ.
				if roster == nil {
					roster, ok = s.nativeRosterUpdates(conn, id, nil)
					s.nativeEvents.Publish(id.AccountID, realtime.Event{Type: "social.changed"})
				}
				ok = ok && s.nativeFetchMessages(conn, id, sentMessages)
			}
			deliveryMu.Unlock()
			if !ok {
				s.logger.Info("native XMPP stopped", "stage", "IQ reply", "bound", bound.Load())
				return
			}
			if jid != "" && !bound.Load() {
				s.nativeRooms.connect(peer, jid)
				_ = conn.SetReadDeadline(time.Time{})
				s.logger.Info("native XMPP resource bound")
			}
			bound.Store(jid != "")
		case "message":
			if stanza.Type == "normal" && stanza.Body == "" {
				// Record protocol shape only. Never log message contents, attributes or addresses.
				for _, child := range stanza.Children {
					if strings.HasPrefix(child.XMLName.Space, "http://playstation.net/np/rt/") {
						names := make([]string, 0, len(child.Children))
						for _, field := range child.Children {
							names = append(names, field.XMLName.Local)
						}
						s.logger.Info("native XMPP message extension", "namespace", child.XMLName.Space, "element", child.XMLName.Local, "fields", names)
					}
				}
			}
			s.logger.Info("native XMPP message", "type", stanza.Type, "has_body", stanza.Body != "", "has_subject", stanza.Subject != "", "has_recipient", stanza.To != "")
			room, _, _ := strings.Cut(stanza.To, "/")
			if jid != "" && strings.HasSuffix(room, "@"+xmppRoomDomain) {
				if !s.nativeRoomMessage(peer, room, stanza) {
					return
				}
				continue
			}
			if jid == "" || !s.nativeXMPPMessage(conn, stanza, id) {
				return
			}
		case "presence":
			if jid == "" {
				continue
			}
			if stanza.To != "" {
				room, _, _ := strings.Cut(stanza.To, "/")
				if strings.HasSuffix(room, "@"+xmppRoomDomain) {
					for _, child := range stanza.Children {
						s.logger.Info("native XMPP room presence", "type", stanza.Type, "namespace", child.XMLName.Space, "element", child.XMLName.Local)
					}
					if !s.nativeRoomPresence(peer, room, stanza) {
						return
					}
					continue
				}
				s.logger.Info("native XMPP directed presence", "type", stanza.Type, "has_id", stanza.ID != "")
				deliveryMu.Lock()
				ok := s.nativeFriendPresence(conn, stanza, id, &roster)
				deliveryMu.Unlock()
				if !ok {
					return
				}
				continue
			}
			presenceMu.Lock()
			wasAvailable := presence != nil
			switch {
			case stanza.Type == "" && presence == nil:
				presence = s.hub.Connect(id.AccountID)
				if presence != nil {
					go drainNativeEvents(presence)
				}
			case stanza.Type == "unavailable" && presence != nil:
				s.hub.Disconnect(presence)
				presence = nil
			}
			available := presence != nil
			presenceMu.Unlock()
			gameChanged := false
			switch {
			case available && stanza.Type == "":
				if game := stanza.Game.validated(); game != (nativeGamePresence{}) {
					gameChanged = s.nativeGames.set(id.AccountID, conn, game)
				} else {
					gameChanged = s.nativeGames.clear(id.AccountID, conn)
				}
			case stanza.Type == "unavailable":
				gameChanged = s.nativeGames.clear(id.AccountID, conn)
			}
			if wasAvailable != available || gameChanged {
				if gameChanged {
					s.logger.Info("native XMPP game presence changed", "playing", s.nativeGames.get(id.AccountID) != (nativeGamePresence{}))
				}
				s.nativePresenceChanged(id.AccountID, !available)
			}
		}
	}
}

func drainNativeEvents(client *realtime.Client) {
	for {
		select {
		case <-client.Done():
			return
		case <-client.Events():
			// This connection tracks availability; nativeEvents handles delivery.
		}
	}
}

func (s *server) nativePresenceChanged(accountID string, disconnected bool) {
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	if disconnected && !s.hub.Online(accountID) {
		_, err := s.db.Exec(ctx, `UPDATE profiles SET last_online_at=GREATEST(last_online_at,$2) WHERE user_id=$1`, accountID, time.Now().UTC())
		if err != nil {
			s.logger.Warn("could not save friend last online", "error", err)
		}
	}
	rows, err := s.db.Query(ctx, `SELECT friend_id FROM friendships WHERE user_id=$1`, accountID)
	if err != nil {
		return // The periodic refresh reconciles missed notifications.
	}
	peers, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	event := realtime.Event{Type: "social.changed"}
	s.nativeEvents.Publish(accountID, event)
	for _, peer := range peers {
		s.nativeEvents.Publish(peer, event)
	}
}

type nativePeerPresence struct {
	online bool
	stamp  string
	game   nativeGamePresence
}

func (s *server) nativeXMPPPeerPresence(conn net.Conn, id compat.TicketIdentity, previous map[string]nativePeerPresence) (map[string]nativePeerPresence, bool) {
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT u.online_id,u.id,p.last_online_at FROM friendships f JOIN users u ON u.id=f.friend_id JOIN profiles p ON p.user_id=u.id
		WHERE f.user_id=$1 AND u.status='active' AND p.privacy<>'private' AND NOT EXISTS (
			SELECT 1 FROM blocked_users b WHERE (b.blocker_id=$1 AND b.blocked_id=u.id) OR (b.blocker_id=u.id AND b.blocked_id=$1)
		) ORDER BY u.online_id LIMIT 1000`, id.AccountID)
	if err != nil {
		return previous, false
	}
	defer rows.Close()
	current := make(map[string]nativePeerPresence)
	for rows.Next() {
		var onlineID, accountID string
		var lastOnline *time.Time
		if err := rows.Scan(&onlineID, &accountID, &lastOnline); err != nil {
			return previous, false
		}
		presence := nativePeerPresence{online: s.hub.Online(accountID)}
		if presence.online {
			presence.game = s.nativeGames.get(accountID)
		} else if lastOnline != nil {
			presence.stamp = lastOnline.UTC().Format(time.RFC3339)
		}
		current[onlineID] = presence
	}
	if rows.Err() != nil {
		return previous, false
	}
	for name, presence := range current {
		if presence == previous[name] {
			continue
		}
		if !sendNativePeerPresence(conn, name, presence) {
			return previous, false
		}
	}
	for name, presence := range previous {
		if _, visible := current[name]; !visible && presence.online && !sendNativePeerPresence(conn, name, nativePeerPresence{}) {
			return previous, false
		}
	}
	return current, true
}

func sendNativePeerPresence(conn net.Conn, name string, presence nativePeerPresence) bool {
	prefix := `<presence from="` + xmppEscape(name) + `@us.np.np.playstation.net/ps3"`
	if presence.online {
		if presence.game == (nativeGamePresence{}) {
			return sendXMPP(conn, prefix+`/>`)
		}
		return sendXMPP(conn, prefix+`>`+presence.game.extension()+`</presence>`)
	}
	prefix += ` type="unavailable"`
	if presence.stamp == "" {
		return sendXMPP(conn, prefix+`/>`)
	}
	return sendXMPP(conn, prefix+`><x xmlns="jabber:x:delay" stamp="`+presence.stamp+`"/></presence>`)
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
	var invite *string
	if payload := stanza.invitePayload(); payload != "" {
		invite = &payload
	}
	body := strings.TrimSpace(stanza.Body)
	if subject := strings.TrimSpace(stanza.Subject); subject != "" {
		body = strings.TrimSpace(subject + "\n" + body)
	}
	if body == "" && invite != nil {
		body = "Game invitation"
	}
	if (stanza.Type != "" && stanza.Type != "chat" && stanza.Type != "normal") || !onlineIDPattern.MatchString(target) || !nativeProfileDomain.MatchString(domain) || body == "" || len(body) > 4096 {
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
		identity := "psn-reborn-xmpp\x00" + recipient + "\x00" + stanza.ID + "\x00" + body
		if invite != nil {
			identity += "\x00" + *invite
		}
		digest := sha256.Sum256([]byte(identity))
		copy(key[:], digest[:])
		key[6] = key[6]&0x0f | 0x80
	}
	key[8] = key[8]&0x3f | 0x80
	clientID := fmt.Sprintf("%x-%x-%x-%x-%x", key[:4], key[4:6], key[6:8], key[8:10], key[10:])
	_, created, err := s.storeMessageWithInvite(ctx, id.AccountID, recipient, clientID, body, &id.Epoch, invite)
	switch {
	case errors.Is(err, errMessageForbidden):
		return nativeMessageError(conn, stanza.ID, "cancel", "not-acceptable")
	case err != nil:
		return nativeMessageError(conn, stanza.ID, "wait", "internal-server-error")
	default:
		if created && invite != nil {
			s.logger.Info("native XMPP game invitation stored")
		}
		return true
	}
}

func nativeMessageError(conn net.Conn, id, kind, condition string) bool {
	return sendXMPP(conn, `<message type="error" id="`+xmppEscape(id)+`"><error type="`+kind+`"><`+condition+` xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></message>`)
}

func (s *server) nativeXMPPAccountActive(id compat.TicketIdentity) bool {
	// The signed ticket expires for new authentication and resource binds.
	// A bound stream stays live while the account and its credential epoch do.
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	var active bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1 AND account_epoch=$2 AND online_id=$3 AND status='active')`, id.AccountID, id.Epoch, id.OnlineID).Scan(&active)
	return err == nil && active
}

func (s *server) nativeXMPPIQ(conn net.Conn, stanza nativeXMPPStanza, id compat.TicketIdentity, jid *string, roster *map[string]string, pendingRoom *nativeRoomReservation) bool {
	if len(stanza.ID) > 256 {
		return false
	}
	if stanza.Type == "result" || stanza.Type == "error" {
		return true
	}
	var payload string
	switch {
	case *jid != "" && stanza.Privacy != nil:
		return s.nativePrivacyIQ(conn, stanza, id, xmppPrivacy, stanza.Privacy)
	case *jid != "" && stanza.SonyPrivacy != nil:
		return s.nativePrivacyIQ(conn, stanza, id, xmppSonyPrivacy, stanza.SonyPrivacy)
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
	case *jid != "" && stanza.Type == "set" && stanza.ID != "" && stanza.has(xmppRoomCreate, "query"):
		// Reserve a room address for this stream. Membership starts with a separate join request.
		if pendingRoom.requestID != stanza.ID {
			var roomID [16]byte
			if _, err := rand.Read(roomID[:]); err != nil {
				return false
			}
			address := fmt.Sprintf("%x@%s", roomID, xmppRoomDomain)
			if !s.nativeRooms.reserve(conn, address) {
				return sendXMPP(conn, `<iq type="error" id="`+xmppEscape(stanza.ID)+`"><error type="cancel"><conflict xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`)
			}
			*pendingRoom = nativeRoomReservation{requestID: stanza.ID, jid: address}
		}
		payload = `<query xmlns="` + xmppRoomCreate + `"><identity jid="` + pendingRoom.jid + `"/></query>`
	case *jid != "" && stanza.Type == "get" && stanza.has("urn:xmpp:ping", "ping"):
	case *jid != "" && stanza.Type == "set" && stanza.Roster != nil:
		// XMB sets roster metadata before sending subscription presence.
		// Only removal changes the graph through roster IQ.
		for _, item := range stanza.Roster.Items {
			if item.Subscription == "remove" {
				if err := s.mutateNativeFriend(id, item.JID, "unsubscribe"); err != nil {
					return sendXMPP(conn, `<iq type="error" id="`+xmppEscape(stanza.ID)+`"><error type="cancel"><not-allowed xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`)
				}
			}
		}
	case *jid != "" && stanza.Type == "get" && stanza.Roster != nil:
		entries, err := s.nativeRosterEntries(id)
		if err != nil {
			return false
		}
		var reply strings.Builder
		reply.WriteString(`<query xmlns="` + xmppRoster + `">`)
		*roster = make(map[string]string, len(entries))
		for _, entry := range entries {
			(*roster)[entry.Name] = entry.Subscription
			reply.WriteString(nativeRosterItem(entry.Name, entry.Subscription))
		}
		reply.WriteString(`</query>`)
		payload = reply.String()
	case *jid != "" && (stanza.Type == "get" || stanza.Type == "set") && stanza.has(xmppStored, "fetch"):
		payload = `<fetch xmlns="` + xmppStored + `"/>`
	case *jid != "" && stanza.Type == "set" && stanza.StoredDelete != nil:
		ids := make([]int64, 0, len(stanza.StoredDelete.Items))
		for _, item := range stanza.StoredDelete.Items {
			if messageID, err := strconv.ParseInt(item.ID, 10, 64); err == nil && messageID > 0 {
				ids = append(ids, messageID)
			}
		}
		ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
		defer cancel()
		if _, err := s.db.Exec(ctx, `INSERT INTO native_message_delivery(message_id, confirmed)
			SELECT id, true FROM messages WHERE recipient_id=$1 AND id=ANY($2::bigint[])
			ON CONFLICT (message_id) DO UPDATE SET confirmed=true`, id.AccountID, ids); err != nil {
			return false
		}
	default:
		return sendXMPP(conn, `<iq type="error" id="`+xmppEscape(stanza.ID)+`"><error type="cancel"><service-unavailable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`)
	}
	return sendXMPP(conn, `<iq type="result" id="`+xmppEscape(stanza.ID)+`">`+payload+`</iq>`)
}

func (s *server) nativeFetchMessages(conn net.Conn, id compat.TicketIdentity, sent map[int64]struct{}) bool {
	ctx, cancel := context.WithTimeout(s.shutdown, 5*time.Second)
	defer cancel()
	sentIDs := make([]int64, 0, len(sent))
	for messageID := range sent {
		sentIDs = append(sentIDs, messageID)
	}
	rows, err := s.db.Query(ctx, `SELECT m.id,u.online_id,m.body,m.created_at,m.native_invite
		FROM messages m JOIN users u ON u.id=m.sender_id
		JOIN users recipient ON recipient.id=m.recipient_id
		JOIN friendships f ON f.user_id=m.recipient_id AND f.friend_id=m.sender_id
		WHERE m.recipient_id=$1 AND recipient.status='active' AND recipient.account_epoch=$2
		AND u.status='active' AND m.created_at > now()-interval '30 days'
		AND (m.native_invite IS NULL OR m.created_at > now()-interval '15 minutes')
		AND NOT EXISTS (SELECT 1 FROM blocked_users b WHERE (b.blocker_id=$1 AND b.blocked_id=u.id) OR (b.blocker_id=u.id AND b.blocked_id=$1))
		AND NOT (m.id=ANY($3::bigint[]))
		AND NOT EXISTS (SELECT 1 FROM native_message_delivery d WHERE d.message_id=m.id AND d.confirmed)
		ORDER BY m.id LIMIT 100`, id.AccountID, id.Epoch, sentIDs)
	if err != nil {
		return false
	}
	type pendingMessage struct {
		id           int64
		sender, body string
		created      time.Time
		invite       *string
	}
	pending, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pendingMessage, error) {
		var item pendingMessage
		err := row.Scan(&item.id, &item.sender, &item.body, &item.created, &item.invite)
		return item, err
	})
	if err != nil {
		return false
	}
	for _, item := range pending {
		messageID := strconv.FormatInt(item.id, 10)
		stamp := item.created.UTC().Format(time.RFC3339)
		expiry := item.created.UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339)
		var kind, invite string
		if item.invite != nil {
			kind, invite = ` type="normal"`, *item.invite
			expiry = item.created.UTC().Add(15 * time.Minute).Format(time.RFC3339)
		}
		// VSH 4.93 dispatches an omitted type to the plain-text message callback.
		if !sendXMPP(conn, `<message`+kind+` from="`+xmppEscape(item.sender)+`@us.np.np.playstation.net/ps3" to="`+xmppEscape(id.OnlineID)+`@us.np.np.playstation.net" id="`+messageID+`"><body>`+xmppEscape(item.body)+`</body>`+invite+`<x xmlns="`+xmppStored+`" id="`+messageID+`" stamp="`+stamp+`" expire="`+expiry+`" delay="1"/></message>`) {
			return false
		}
		sent[item.id] = struct{}{}
	}
	return true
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
