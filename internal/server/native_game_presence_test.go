package server

import (
	"encoding/xml"
	"net"
	"strings"
	"testing"
)

func TestNativeGamePresenceRoundTrip(t *testing.T) {
	var incoming nativeXMPPStanza
	const stanza = `<presence xmlns="jabber:client" from="forged"><x xmlns="http://playstation.net/np/rt/presence"><mode>game</mode><origin>NPUB31419</origin><defaultName>Minecraft &amp; Friends</defaultName><localLang>1</localLang><gameSpecified>private</gameSpecified></x></presence>`
	if err := xml.Unmarshal([]byte(stanza), &incoming); err != nil {
		t.Fatal(err)
	}
	game := incoming.Game.validated()
	if game.DefaultName != "Minecraft & Friends" || game.Origin != "NPUB31419" {
		t.Fatalf("game = %+v", game)
	}
	extension := game.extension()
	if strings.Contains(extension, "private") || strings.Contains(extension, "forged") {
		t.Fatalf("unexpected forwarded data: %s", extension)
	}
	var outgoing nativeXMPPStanza
	if err := xml.Unmarshal([]byte(`<presence>`+extension+`</presence>`), &outgoing); err != nil || outgoing.Game == nil || *outgoing.Game != game {
		t.Fatalf("round trip: %s, %v", extension, err)
	}
}

func TestNativeGamePresenceDisconnect(t *testing.T) {
	var registry nativeGameRegistry
	older, newer := net.Pipe()
	defer older.Close()
	defer newer.Close()
	game := nativeGamePresence{Mode: "game", DefaultName: "Minecraft"}
	registry.set("account", older, game)
	registry.set("account", newer, game)
	if registry.clear("account", older) || registry.get("account") != game {
		t.Fatal("old connection cleared the current game")
	}
	if !registry.clear("account", newer) || registry.get("account") != (nativeGamePresence{}) {
		t.Fatal("current connection left stale game presence")
	}
}
