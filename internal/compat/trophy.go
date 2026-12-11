package compat

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type trophyBackend interface {
	Games(string) ([]trophyGame, error)
	Exchange(string, []byte) ([]trophyGame, error)
}

type trophyGame struct { CommunicationID string `json:"communication_id"`; Trophies []trophyUnlock `json:"trophies"` }
type trophyUnlock struct { ID int `json:"id"`; EarnedAt int64 `json:"earned_at"`; Grade string `json:"grade"` }

type TrophyGateway struct { Signer *NativeTicketSigner; Backend trophyBackend }

func (g TrophyGateway) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /trophy/sec/sync_trophies", g.sync)
	for _, operation := range []string{"get_multi_user_info_privacy", "get_title_list_privacy", "get_modified_title_privacy", "get_latest_trophies_privacy"} {
		mux.HandleFunc("POST /trophy/sec/"+operation, g.read)
	}
}

type trophyRequest struct { XMLName xml.Name; Ticket string `xml:"ticket"`; JID string `xml:"jid"`; List trophyList `xml:"list"` }
type trophyList struct { Info []trophyInfo `xml:"info"` }
type trophyInfo struct { CommunicationID string `xml:"npcommid,attr"`; Trophies []trophyWire `xml:"trophies>trophy"` }
type trophyWire struct { ID string `xml:"id,attr"`; Type string `xml:"type,attr"`; Timestamp string `xml:",chardata"` }

func (g TrophyGateway) identity(w http.ResponseWriter, r *http.Request) (TicketIdentity, trophyRequest, bool) {
	var req trophyRequest
	decoder := xml.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF { http.Error(w, "invalid trophy request", 400); return TicketIdentity{}, req, false }
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(req.Ticket), "")); if err != nil { http.Error(w,"invalid ticket",401); return TicketIdentity{},req,false }
	id, err := g.Signer.Verify(raw, time.Now()); if err != nil { http.Error(w,"invalid ticket",401); return TicketIdentity{},req,false }
	return id, req, true
}

func (g TrophyGateway) read(w http.ResponseWriter, r *http.Request) {
	id, _, ok := g.identity(w,r); if !ok || g.Backend == nil { if ok { http.Error(w,"trophy backend unavailable",503) }; return }
	games, err := g.Backend.Games(id.AccountID); if err != nil { http.Error(w,"trophy backend unavailable",503); return }
	body, _ := json.Marshal(games); w.Header().Set("Content-Type","application/json"); _, _ = w.Write(body)
}

func (g TrophyGateway) sync(w http.ResponseWriter, r *http.Request) {
	id, req, ok := g.identity(w,r); if !ok || g.Backend == nil { if ok { http.Error(w,"trophy backend unavailable",503) }; return }
	for _, set := range req.List.Info {
		entries := make([]trophyUnlock,0,len(set.Trophies))
		for _, item := range set.Trophies { number, err := strconv.Atoi(item.ID); if err != nil || number < 1 { http.Error(w,"invalid trophy id",400); return }; stamp, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(item.Timestamp)); if err != nil { http.Error(w,"invalid trophy timestamp",400); return }; grades:=map[string]string{"0":"bronze","1":"silver","2":"gold","3":"platinum"}; grade, ok:=grades[item.Type]; if !ok { http.Error(w,"invalid trophy grade",400); return }; entries=append(entries,trophyUnlock{ID:number-1,EarnedAt:stamp.Unix(),Grade:grade}) }
		payload, _ := json.Marshal(map[string]any{"communication_id":set.CommunicationID,"trophies":entries}); if _, err := g.Backend.Exchange(id.AccountID,payload); err != nil { http.Error(w,"trophy backend unavailable",503); return }
	}
	w.Header().Set("Content-Type","text/xml; charset=utf-8"); _, _ = io.WriteString(w,"<?xml version=\"1.0\" encoding=\"UTF-8\"?><nptrophy result=\"00\"></nptrophy>")
}
