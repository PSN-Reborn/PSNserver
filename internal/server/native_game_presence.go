package server

import (
	"encoding/xml"
	"net"
	"strconv"
	"sync"
)

type nativeGamePresence struct {
	Mode        string `xml:"mode"`
	Origin      string `xml:"origin,omitempty"`
	DefaultName string `xml:"defaultName,omitempty"`
	LocalName   string `xml:"localName,omitempty"`
	LocalLang   string `xml:"localLang,omitempty"`
}

func (game *nativeGamePresence) validated() nativeGamePresence {
	if game == nil || game.Mode != "game" {
		return nativeGamePresence{}
	}
	// VSH checks the XML-escaped size against its 128-byte receive buffers.
	validName := func(text string) string {
		if len(xmppEscape(text)) >= 128 {
			return ""
		}
		return text
	}
	result := nativeGamePresence{Mode: "game", DefaultName: validName(game.DefaultName), LocalName: validName(game.LocalName)}
	if result.DefaultName == "" && result.LocalName == "" {
		return nativeGamePresence{}
	}
	if len(game.Origin) <= 12 {
		result.Origin = game.Origin
	}
	if lang, err := strconv.ParseUint(game.LocalLang, 10, 8); err == nil {
		result.LocalLang = strconv.FormatUint(lang, 10)
	}
	return result
}

func (game nativeGamePresence) extension() string {
	data, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"http://playstation.net/np/rt/presence x"`
		nativeGamePresence
	}{nativeGamePresence: game})
	return string(data)
}

type nativeGameSession struct {
	owner net.Conn
	game  nativeGamePresence
}

type nativeGameRegistry struct {
	mu       sync.Mutex
	sessions map[string]nativeGameSession
}

func (r *nativeGameRegistry) set(accountID string, conn net.Conn, game nativeGamePresence) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions == nil {
		r.sessions = make(map[string]nativeGameSession)
	}
	previous := r.sessions[accountID]
	r.sessions[accountID] = nativeGameSession{owner: conn, game: game}
	return previous.game != game
}

func (r *nativeGameRegistry) clear(accountID string, conn net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, ok := r.sessions[accountID]; ok && current.owner == conn {
		delete(r.sessions, accountID)
		return true
	}
	return false
}

func (r *nativeGameRegistry) get(accountID string) nativeGamePresence {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[accountID].game
}
