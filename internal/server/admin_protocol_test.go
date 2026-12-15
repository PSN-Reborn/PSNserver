package server

import (
	"strings"
	"testing"
)

func TestXMPPProbeFeatures(t *testing.T) {
	start := `<stream:stream xmlns:stream="http://etherx.jabber.org/streams"><stream:features>`
	for _, tc := range []struct{ xml, want string }{
		{start + `<mechanisms xmlns="urn:ietf:params:xml:ns:xmpp-sasl"><mechanism>I5R-TICKET-AUTH</mechanism></mechanisms></stream:features>`, "stream_features_verified_auth_not_tested"},
		{start + `<mechanism xmlns="wrong">I5R-TICKET-AUTH</mechanism></stream:features>`, "ticket_auth_not_advertised"},
		{start + `<mechanisms`, "invalid_or_incomplete_features"},
		{`<html/>`, "unexpected_stream"},
	} {
		if got := readXMPPFeatures(strings.NewReader(tc.xml)); got != tc.want {
			t.Fatalf("got %s want %s", got, tc.want)
		}
	}
}
