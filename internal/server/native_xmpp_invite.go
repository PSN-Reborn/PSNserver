package server

import (
	"encoding/base64"
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
)

const nativeInviteMIME = "application/x-ps3-invitedata"
const nativeBootInviteMIME = "application/x-ps3-boot-invitedata"

var nativeInviteContext = regexp.MustCompile(`^[A-Z0-9]{9}_[0-9]{2}$`)
var nativeInviteMessageKind = regexp.MustCompile(`^[A-Za-z0-9_-]{1,3}$`)

type nativeInviteContent struct {
	XMLName xml.Name           `xml:"http://playstation.net/np/rt/content x"`
	Context string             `xml:"context,attr,omitempty"`
	Header  *nativeInviteData  `xml:"data"`
	Inline  []nativeInviteData `xml:"inline"`
}

type nativeInviteData struct {
	Type string `xml:"type,attr,omitempty"`
	Name string `xml:"name,attr,omitempty"`
	Size string `xml:"size,attr,omitempty"`
	Text string `xml:",chardata"`
}

type nativeInviteKind struct {
	XMLName xml.Name `xml:"http://playstation.net/np/rt/message x"`
	Kind    string   `xml:"message_kind,attr,omitempty"`
	Convert string   `xml:"convert_type,attr,omitempty"`
}

func (stanza nativeXMPPStanza) invitePayload() string {
	content := stanza.InviteContent
	if content == nil || content.Header == nil || len(content.Inline) != 1 || (content.Context != "" && !nativeInviteContext.MatchString(content.Context)) {
		return ""
	}
	inline := content.Inline[0]
	if inline.Type != nativeInviteMIME && inline.Type != nativeBootInviteMIME {
		return ""
	}
	clean := nativeInviteContent{Context: content.Context}
	for _, data := range []*nativeInviteData{content.Header, &inline} {
		if len(data.Name) > 256 {
			return ""
		}
		encoded := strings.Join(strings.Fields(data.Text), "")
		if len(encoded) > 3500 {
			return ""
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(decoded) == 0 {
			return ""
		}
		value := nativeInviteData{Name: data.Name, Text: base64.StdEncoding.EncodeToString(decoded)}
		if data == &inline {
			value.Type = inline.Type
			if inline.Size != "" {
				value.Size = strconv.Itoa(len(decoded))
			}
			clean.Inline = []nativeInviteData{value}
		} else {
			clean.Header = &value
		}
	}
	var payload strings.Builder
	if kind := stanza.InviteKind; kind != nil {
		if kind.Kind != "" && !nativeInviteMessageKind.MatchString(kind.Kind) {
			return ""
		}
		if kind.Convert != "" {
			if _, err := strconv.ParseInt(kind.Convert, 10, 32); err != nil {
				return ""
			}
		}
		data, _ := xml.Marshal(kind)
		payload.Write(data)
	}
	data, _ := xml.Marshal(clean)
	payload.Write(data)
	return payload.String()
}
