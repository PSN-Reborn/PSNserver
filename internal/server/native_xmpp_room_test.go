package server

import (
	"bytes"
	"encoding/xml"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
)

type roomTestConn struct {
	net.Conn
	output bytes.Buffer
}

func (conn *roomTestConn) SetWriteDeadline(time.Time) error { return nil }

func (conn *roomTestConn) Write(p []byte) (int, error) { return conn.output.Write(p) }

func checkNativeRoomExchange(t *testing.T, s *server, ownerID, guestID compat.TicketIdentity) {
	t.Helper()
	ownerConn, guestConn := &roomTestConn{}, &roomTestConn{}
	owner := &nativeRoomPeer{conn: ownerConn, identity: ownerID}
	guest := &nativeRoomPeer{conn: guestConn, identity: guestID}
	s.nativeRooms.connect(owner, ownerID.OnlineID+"@us.np.np.playstation.net/ps3")
	s.nativeRooms.connect(guest, guestID.OnlineID+"@us.np.np.playstation.net/ps3")
	t.Cleanup(func() { s.nativeRooms.disconnect(guest); s.nativeRooms.disconnect(owner) })
	room := "integration@" + xmppRoomDomain
	if !s.nativeRooms.reserve(owner.conn, room) {
		t.Fatal("room reservation failed")
	}
	parse := func(raw string) nativeXMPPStanza {
		t.Helper()
		var stanza nativeXMPPStanza
		if err := xml.Unmarshal([]byte(raw), &stanza); err != nil {
			t.Fatal(err)
		}
		return stanza
	}
	join := func(peer *nativeRoomPeer) {
		t.Helper()
		stanza := parse(`<presence to="` + room + `/` + peer.identity.OnlineID + `"><x xmlns="` + xmppMUC + `"/><x xmlns="` + xmppRoomJoin + `"/></presence>`)
		if !s.nativeRoomPresence(peer, room, stanza) {
			t.Fatal("room presence failed")
		}
	}
	join(owner)
	join(guest)
	if got := guestConn.output.String(); !strings.Contains(got, `<forbidden `) || strings.Contains(got, `code="110"`) {
		t.Fatalf("uninvited guest joined: %s", got)
	}
	guestConn.output.Reset()
	invite := parse(`<message to="` + room + `"><x xmlns="` + xmppMUCUser + `"><invite to="` + guest.jid + `"/></x></message>`)
	if !s.nativeRoomMessage(owner, room, invite) || !strings.Contains(guestConn.output.String(), `<invite from="`+owner.jid+`"/>`) {
		t.Fatalf("invitation not delivered: %s", guestConn.output.String())
	}
	ownerConn.output.Reset()
	guestConn.output.Reset()
	join(guest)
	if got := guestConn.output.String(); !strings.Contains(got, `jid="`+owner.jid+`"`) || !strings.Contains(got, `<status code="110"/>`) {
		t.Fatalf("guest missing roster or self-presence: %s", got)
	}
	if got := ownerConn.output.String(); !strings.Contains(got, `jid="`+guest.jid+`"`) || strings.Contains(got, `code="110"`) {
		t.Fatalf("owner missing guest presence: %s", got)
	}
	for _, sender := range []*nativeRoomPeer{owner, guest} {
		ownerConn.output.Reset()
		guestConn.output.Reset()
		message := parse(`<message type="groupchat"><body>Hello &amp; goodbye</body></message>`)
		if !s.nativeRoomMessage(sender, room, message) {
			t.Fatal("room message failed")
		}
		for _, conn := range []*roomTestConn{ownerConn, guestConn} {
			if got := conn.output.String(); !strings.Contains(got, `from="`+room+`/`+sender.identity.OnlineID+`"`) || !strings.Contains(got, `<body>Hello &amp; goodbye</body>`) {
				t.Fatalf("group message missing sender or body: %s", got)
			}
		}
	}
}

func TestNativeXMPPRoomCreate(t *testing.T) {
	var s server
	var room nativeRoomReservation
	var roster map[string]string
	var jid string
	var stanza nativeXMPPStanza
	err := xml.Unmarshal([]byte(`<iq xmlns="jabber:client" type="set" id="room-1"><query xmlns="`+xmppRoomCreate+`"/></iq>`), &stanza)
	if err != nil {
		t.Fatal(err)
	}
	exchange := func(write func(net.Conn) bool) string {
		t.Helper()
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		done := make(chan bool, 1)
		go func() {
			done <- write(server)
			_ = server.Close()
		}()
		buf := make([]byte, 1024)
		n, err := client.Read(buf)
		if err != nil || !<-done {
			t.Fatalf("read room IQ reply: %v", err)
		}
		return string(buf[:n])
	}
	// Every exchange uses a fresh pipe for capture; keep room ownership on the
	// same stream while swapping only its transport.
	transport := &nativeXMPPConn{}
	reply := func() string {
		return exchange(func(conn net.Conn) bool {
			transport.Conn = conn
			return s.nativeXMPPIQ(transport, stanza, compat.TicketIdentity{}, &jid, &roster, &room)
		})
	}
	if got := reply(); !strings.Contains(got, `<service-unavailable `) || room.jid != "" {
		t.Fatalf("unbound room request: %s", got)
	}
	jid = "Kernel@us.np.np.playstation.net/ps3"
	first := reply()
	roomJID := room.jid
	if !strings.HasSuffix(roomJID, "@"+xmppRoomDomain) || first != `<iq type="result" id="room-1"><query xmlns="`+xmppRoomCreate+`"><identity jid="`+roomJID+`"/></query></iq>` {
		t.Fatalf("unexpected room reply: %s", first)
	}
	if got := reply(); got != first {
		t.Fatalf("retried room request got a different result: %s", got)
	}
	stanza.ID = "room-2"
	if got := reply(); room.jid == roomJID || !strings.Contains(got, `id="room-2"`) {
		t.Fatalf("new room request did not get a fresh JID: %s", got)
	}
	var join nativeXMPPStanza
	if err := xml.Unmarshal([]byte(`<presence to="`+room.jid+`/Kernel"><x xmlns="`+xmppMUC+`"/><x xmlns="`+xmppRoomJoin+`"/></presence>`), &join); err != nil {
		t.Fatal(err)
	}
	peer := &nativeRoomPeer{conn: transport, jid: jid, identity: compat.TicketIdentity{OnlineID: "Kernel"}}
	presence := func(conn net.Conn) bool {
		transport.Conn = conn
		return s.nativeRoomPresence(peer, room.jid, join)
	}
	joined := exchange(presence)
	if !strings.Contains(joined, `from="`+join.To+`" to="`+jid+`"`) || !strings.Contains(joined, `<status code="110"/>`) {
		t.Fatalf("unexpected self-presence: %s", joined)
	}
	if got := exchange(presence); got != joined {
		t.Fatalf("repeated join changed occupant: %s", got)
	}
	join.Type = "unavailable"
	if got := exchange(presence); s.nativeRooms.rooms[room.jid] != nil || !strings.Contains(got, `type="unavailable"`) {
		t.Fatalf("leave did not clear occupant: %s", got)
	}
}
