package server

import (
	"encoding/xml"
	"net"
	"strings"
	"testing"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
)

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
	reply := func() string {
		return exchange(func(conn net.Conn) bool {
			return s.nativeXMPPIQ(conn, stanza, compat.TicketIdentity{}, &jid, &roster, &room)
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
	presence := func(conn net.Conn) bool { return room.presence(conn, join, jid, "Kernel") }
	joined := exchange(presence)
	if room.occupant != join.To || !strings.Contains(joined, `from="`+join.To+`" to="`+jid+`"`) || !strings.Contains(joined, `<status code="110"/>`) {
		t.Fatalf("unexpected self-presence: %s", joined)
	}
	if got := exchange(presence); got != joined {
		t.Fatalf("repeated join changed occupant: %s", got)
	}
	join.Type = "unavailable"
	if got := exchange(presence); room.occupant != "" || !strings.Contains(got, `type="unavailable"`) {
		t.Fatalf("leave did not clear occupant: %s", got)
	}
}
