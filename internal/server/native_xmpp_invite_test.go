package server

import (
	"encoding/base64"
	"encoding/xml"
	"strings"
	"testing"
)

func TestNativeInvitePayload(t *testing.T) {
	attachment := base64.StdEncoding.EncodeToString(make([]byte, 56))
	const header = `<message><x xmlns="http://playstation.net/np/rt/message" message_kind="123"/><x xmlns="http://playstation.net/np/rt/content" context="NPWR05636_00"><data name="12">AQID</data>`
	for _, tc := range []struct {
		name, inline string
		valid        bool
	}{
		{"invite", `<inline type="application/x-ps3-invitedata" size="56">` + attachment + `</inline>`, true},
		{"boot invite", `<inline type="application/x-ps3-boot-invitedata">` + attachment + `</inline>`, true},
		{"external content", `<uri type="application/x-ps3-invitedata">https://example.test/file</uri>`, false},
		{"invalid base64", `<inline type="application/x-ps3-invitedata">!!!</inline>`, false},
		{"unrelated attachment", `<inline type="application/x-ps3-gamedata">` + attachment + `</inline>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stanza nativeXMPPStanza
			if err := xml.Unmarshal([]byte(header+tc.inline+`</x></message>`), &stanza); err != nil {
				t.Fatal(err)
			}
			payload := stanza.invitePayload()
			if (payload != "") != tc.valid {
				t.Fatalf("unexpected invite payload: %q", payload)
			}
			if tc.valid && (!strings.Contains(payload, tc.inline) || !strings.Contains(payload, `context="NPWR05636_00"`) || !strings.Contains(payload, `message_kind="123"`)) {
				t.Fatalf("missing invitation fields: %q", payload)
			}
		})
	}
}
