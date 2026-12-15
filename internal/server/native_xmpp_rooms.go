package server

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
)

type nativeRoomPeer struct {
	conn     net.Conn
	identity compat.TicketIdentity
	jid      string
}

type nativeChatRoom struct {
	owner   net.Conn
	invited map[string]struct{}
	members map[*nativeRoomPeer]string
}

type nativeRoomRegistry struct {
	mu    sync.Mutex
	rooms map[string]*nativeChatRoom
	peers map[*nativeRoomPeer]struct{}
}

func (r *nativeRoomRegistry) connect(peer *nativeRoomPeer, jid string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	peer.jid = jid
	if r.peers == nil {
		r.peers = make(map[*nativeRoomPeer]struct{})
	}
	r.peers[peer] = struct{}{}
}

func (r *nativeRoomRegistry) connected(accountID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for peer := range r.peers {
		if peer.identity.AccountID == accountID {
			return true
		}
	}
	return false
}

func (r *nativeRoomRegistry) reserve(owner net.Conn, jid string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rooms[jid] != nil {
		return true
	}
	for address, room := range r.rooms {
		if room.owner == owner {
			if len(room.members) != 0 {
				return false
			}
			delete(r.rooms, address)
		}
	}
	if r.rooms == nil {
		r.rooms = make(map[string]*nativeChatRoom)
	}
	r.rooms[jid] = &nativeChatRoom{owner: owner, invited: make(map[string]struct{}), members: make(map[*nativeRoomPeer]string)}
	return true
}

func (r *nativeRoomRegistry) disconnect(peer *nativeRoomPeer) {
	r.mu.Lock()
	delete(r.peers, peer)
	var rooms []string
	for jid, room := range r.rooms {
		if room.owner == peer.conn || room.members[peer] != "" {
			rooms = append(rooms, jid)
		}
	}
	r.mu.Unlock()
	for _, jid := range rooms {
		r.leave(peer, jid, false)
	}
}

func (r *nativeRoomRegistry) leave(peer *nativeRoomPeer, jid string, reply bool) bool {
	r.mu.Lock()
	room := r.rooms[jid]
	if room == nil {
		r.mu.Unlock()
		return true
	}
	occupant := room.members[peer]
	delete(room.members, peer)
	members := make(map[*nativeRoomPeer]string, len(room.members))
	for member, nick := range room.members {
		members[member] = nick
	}
	owner := room.owner == peer.conn
	if owner {
		delete(r.rooms, jid)
	}
	r.mu.Unlock()
	if occupant == "" {
		return true
	}
	for member, nick := range members {
		if !sendXMPP(member.conn, roomPresence(occupant, member.jid, "", owner, false, true)) ||
			(owner && !sendXMPP(member.conn, roomPresence(nick, member.jid, "", false, true, true))) {
			_ = member.conn.Close()
		}
	}
	return !reply || sendXMPP(peer.conn, roomPresence(occupant, peer.jid, "", owner, true, true))
}

func (s *server) nativeRoomPresence(peer *nativeRoomPeer, jid string, stanza nativeXMPPStanza) bool {
	if stanza.Type == "unavailable" {
		return s.nativeRooms.leave(peer, jid, true)
	}
	if stanza.Type != "" || !stanza.has(xmppMUC, "x") || !stanza.has(xmppRoomJoin, "x") {
		return true
	}
	r := &s.nativeRooms
	r.mu.Lock()
	room := r.rooms[jid]
	var owner *nativeRoomPeer
	if room != nil {
		for member := range room.members {
			if member.conn == room.owner {
				owner = member
				break
			}
		}
	}
	r.mu.Unlock()
	if owner != nil && owner != peer && !s.nativeRoomFriends(owner, peer) {
		return roomPresenceError(peer, jid, "forbidden")
	}
	return r.join(peer, jid, stanza.To)
}

func (r *nativeRoomRegistry) join(peer *nativeRoomPeer, jid, to string) bool {
	_, nick, _ := strings.Cut(to, "/")
	if nick == "" {
		nick = peer.identity.OnlineID
	}
	if len(nick) > 128 || strings.Contains(nick, "/") {
		return roomPresenceError(peer, jid, "jid-malformed")
	}
	occupant := jid + "/" + nick
	r.mu.Lock()
	room := r.rooms[jid]
	if room == nil {
		r.mu.Unlock()
		return roomPresenceError(peer, jid, "item-not-found")
	}
	owner := room.owner == peer.conn
	_, invited := room.invited[peer.identity.AccountID]
	previous := room.members[peer]
	if !owner && !invited && previous == "" {
		r.mu.Unlock()
		return roomPresenceError(peer, jid, "forbidden")
	}
	if previous != "" {
		r.mu.Unlock()
		return sendXMPP(peer.conn, roomPresence(previous, peer.jid, peer.jid, owner, true, false))
	}
	members := make(map[*nativeRoomPeer]string, len(room.members))
	for member, address := range room.members {
		if address == occupant || member.identity.AccountID == peer.identity.AccountID {
			r.mu.Unlock()
			return roomPresenceError(peer, jid, "conflict")
		}
		members[member] = address
	}
	room.members[peer] = occupant
	delete(room.invited, peer.identity.AccountID)
	r.mu.Unlock()
	for member, address := range members {
		if !sendXMPP(peer.conn, roomPresence(address, peer.jid, member.jid, member.conn == room.owner, false, false)) {
			return false
		}
		if !sendXMPP(member.conn, roomPresence(occupant, member.jid, peer.jid, owner, false, false)) {
			_ = member.conn.Close()
		}
	}
	return sendXMPP(peer.conn, roomPresence(occupant, peer.jid, peer.jid, owner, true, false))
}

func roomPresenceError(peer *nativeRoomPeer, jid, condition string) bool {
	return sendXMPP(peer.conn, `<presence type="error" from="`+xmppEscape(jid)+`" to="`+xmppEscape(peer.jid)+`"><error type="cancel"><`+condition+` xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></presence>`)
}

func roomPresence(occupant, recipient, member string, owner, self, leaving bool) string {
	affiliation, role, kind, status := "member", "participant", "", ""
	if owner {
		affiliation, role = "owner", "moderator"
	}
	if leaving {
		role, kind = "none", ` type="unavailable"`
	}
	if self {
		status = `<status code="110"/>`
	}
	itemJID := ""
	if member != "" {
		itemJID = ` jid="` + xmppEscape(member) + `"`
	}
	return `<presence` + kind + ` from="` + xmppEscape(occupant) + `" to="` + xmppEscape(recipient) + `"><x xmlns="` + xmppMUCUser + `"><item affiliation="` + affiliation + `" role="` + role + `"` + itemJID + `/>` + status + `</x></presence>`
}

func (s *server) nativeRoomFriends(sender, recipient *nativeRoomPeer) bool {
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	var allowed bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM friendships WHERE user_id=$1 AND friend_id=$2)
		AND EXISTS (SELECT 1 FROM users WHERE id=$1 AND status='active' AND account_epoch=$3)
		AND EXISTS (SELECT 1 FROM users WHERE id=$2 AND status='active' AND account_epoch=$4)
		AND NOT EXISTS (SELECT 1 FROM blocked_users WHERE (blocker_id=$1 AND blocked_id=$2) OR (blocker_id=$2 AND blocked_id=$1))`,
		sender.identity.AccountID, recipient.identity.AccountID, sender.identity.Epoch, recipient.identity.Epoch).Scan(&allowed)
	return err == nil && allowed
}

func (s *server) nativeRoomMessage(peer *nativeRoomPeer, jid string, stanza nativeXMPPStanza) bool {
	if stanza.Type == "error" {
		return true
	}
	if len(stanza.ID) > 256 {
		return false
	}
	r := &s.nativeRooms
	r.mu.Lock()
	room := r.rooms[jid]
	if room == nil || room.members[peer] == "" {
		r.mu.Unlock()
		return nativeMessageError(peer.conn, stanza.ID, "auth", "forbidden")
	}
	occupant := room.members[peer]
	if stanza.RoomInvite != nil && stanza.RoomInvite.Invite != nil && stanza.Type == "" {
		address, _, _ := strings.Cut(stanza.RoomInvite.Invite.To, "/")
		onlineID, domain, _ := strings.Cut(address, "@")
		var recipients []*nativeRoomPeer
		if room.owner == peer.conn && onlineIDPattern.MatchString(onlineID) && nativeProfileDomain.MatchString(domain) {
			for recipient := range r.peers {
				if recipient != peer && strings.EqualFold(recipient.identity.OnlineID, onlineID) {
					recipients = append(recipients, recipient)
				}
			}
		}
		r.mu.Unlock()
		delivered := false
		for _, recipient := range recipients {
			if !s.nativeRoomFriends(peer, recipient) {
				continue
			}
			r.mu.Lock()
			_, connected := r.peers[recipient]
			if !connected || r.rooms[jid] != room || room.members[peer] == "" || len(room.invited)+len(room.members) >= 16 {
				r.mu.Unlock()
				continue
			}
			room.invited[recipient.identity.AccountID] = struct{}{}
			r.mu.Unlock()
			if sendXMPP(recipient.conn, `<message from="`+xmppEscape(jid)+`" to="`+xmppEscape(recipient.jid)+`"><x xmlns="`+xmppMUCUser+`"><invite from="`+xmppEscape(peer.jid)+`"/></x></message>`) {
				delivered = true
			} else {
				_ = recipient.conn.Close()
			}
		}
		return delivered || nativeMessageError(peer.conn, stanza.ID, "cancel", "not-acceptable")
	}
	body := stanza.Body
	if stanza.Type != "groupchat" || strings.TrimSpace(body) == "" || len(body) > 4096 {
		r.mu.Unlock()
		return nativeMessageError(peer.conn, stanza.ID, "modify", "bad-request")
	}
	members := make([]*nativeRoomPeer, 0, len(room.members))
	for member := range room.members {
		members = append(members, member)
	}
	r.mu.Unlock()
	for _, member := range members {
		if member != peer && !s.nativeRoomFriends(peer, member) {
			continue
		}
		if !sendXMPP(member.conn, `<message type="groupchat" from="`+xmppEscape(occupant)+`" to="`+xmppEscape(member.jid)+`"><body>`+xmppEscape(body)+`</body></message>`) {
			if member == peer {
				return false
			}
			_ = member.conn.Close()
		}
	}
	return true
}
