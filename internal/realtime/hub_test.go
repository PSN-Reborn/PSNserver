package realtime

import "testing"

func TestHubPresenceAndBackpressure(t *testing.T) {
	hub := NewHub()
	first := hub.Connect("user")
	second := hub.Connect("user")
	hub.Disconnect(first)
	if !hub.Online("user") {
		t.Fatal("one disconnect made remaining connection offline")
	}
	for range cap(second.events) + 1 {
		hub.Publish("user", Event{Version: 1, Type: "test"})
	}
	select {
	case <-second.Done():
	default:
		t.Fatal("full queue did not disconnect client")
	}
	hub.Disconnect(second)
	if hub.Online("user") {
		t.Fatal("user remained online after final disconnect")
	}
}
