package server

import (
	"encoding/json"
	"testing"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/realtime"
)

func TestAdminPlayerShowsBoundPS3Connection(t *testing.T) {
	s := server{hub: realtime.NewHub()}
	peer := &nativeRoomPeer{identity: compat.TicketIdentity{AccountID: "test-account"}}
	check := func(want bool) {
		t.Helper()
		card, err := s.adminPlayerCard(json.RawMessage(`{"id":"test-account","status":"active"}`))
		if err != nil {
			t.Fatal(err)
		}
		var player struct{ Online bool }
		if err := json.Unmarshal(card, &player); err != nil || player.Online != want {
			t.Fatalf("card %s: want online=%v, decode error=%v", card, want, err)
		}
	}
	check(false)
	s.nativeRooms.connect(peer, "ps3@example.test/PS3")
	check(true)
	s.nativeRooms.disconnect(peer)
	check(false)
}
