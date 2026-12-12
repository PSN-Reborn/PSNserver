package server

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

var nativeProfileDomain = regexp.MustCompile(`^[a-z]{2}\.np\.(np|community)\.playstation\.net$`)

type nativeXMLRequest struct {
	XMLName  xml.Name
	Ticket   string            `xml:"ticket"`
	JID      string            `xml:"jid"`
	Trophies []nativeTrophySet `xml:"list>info"`
}

type nativeProfile struct {
	XMLName   xml.Name `xml:"profile"`
	Result    string   `xml:"result,attr"`
	JID       string   `xml:"jid"`
	Name      string   `xml:"onlinename"`
	Country   string   `xml:"country"`
	Language1 string   `xml:"language1"`
	Language2 string   `xml:"language2"`
	Language3 string   `xml:"language3"`
	About     string   `xml:"aboutme"`
	Avatar    string   `xml:"avatarurl"`
	PTLP      string   `xml:"ptlp"`
}

func (s *server) nativeSelfProfile(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner) {
	_, id, ok := readNativeTicket(w, r, signer)
	if !ok {
		return
	}
	profile := nativeProfile{Result: "00", JID: id.OnlineID + "@us.np.np.playstation.net", Country: "us", Language1: "1", PTLP: "0"}
	err := s.db.QueryRow(r.Context(), `SELECT u.display_name, p.description FROM users u JOIN profiles p ON p.user_id=u.id
		WHERE u.id=$1 AND u.account_epoch=$2 AND u.status='active' AND u.online_id=$3`, id.AccountID, id.Epoch, id.OnlineID).
		Scan(&profile.Name, &profile.About)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	writeNativeProfile(w, profile)
}

func (s *server) nativePublicProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	request, ok := readNativeXML(w, r, 16<<10)
	if !ok {
		return
	}
	jid, _, _ := strings.Cut(request.JID, "/")
	name, domain, ok := strings.Cut(jid, "@")
	if !ok || !onlineIDPattern.MatchString(name) || !nativeProfileDomain.MatchString(domain) {
		http.Error(w, "invalid profile JID", http.StatusBadRequest)
		return
	}
	profile := nativeProfile{Result: "00", JID: jid, Country: "us", Language1: "1", PTLP: "0"}
	err := s.db.QueryRow(r.Context(), `SELECT u.display_name FROM users u JOIN profiles p ON p.user_id=u.id
		WHERE u.online_id_normalized=$1 AND u.status='active' AND p.privacy='public'`, strings.ToLower(name)).Scan(&profile.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	writeNativeProfile(w, profile)
}

func readNativeXML(w http.ResponseWriter, r *http.Request, limit int64) (nativeXMLRequest, bool) {
	var request nativeXMLRequest
	decoder := xml.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid XML request", http.StatusBadRequest)
		return request, false
	}
	return request, true
}

func readNativeTicket(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner) (nativeXMLRequest, compat.TicketIdentity, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return nativeXMLRequest{}, compat.TicketIdentity{}, false
	}
	request, ok := readNativeXML(w, r, 128<<10)
	if !ok {
		return request, compat.TicketIdentity{}, false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(request.Ticket), ""))
	if err != nil {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return request, compat.TicketIdentity{}, false
	}
	verify := signer.Verify
	if r.URL.Path == "/basic_view/sec/get_self_profile" {
		verify = signer.VerifyProfileTicket
	}
	id, err := verify(raw, time.Now())
	if err != nil || !isNativeXMBService(id.Service) {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return request, compat.TicketIdentity{}, false
	}
	return request, id, true
}

func verifyNativeXMBTicket(signer *compat.NativeTicketSigner, raw []byte) (compat.TicketIdentity, error) {
	id, err := signer.Verify(raw, time.Now())
	if err != nil || !isNativeXMBService(id.Service) {
		return compat.TicketIdentity{}, compat.ErrInvalidTicket
	}
	return id, nil
}

func isNativeXMBService(service string) bool {
	return service == "IV0001-NPXS01001_00" || service == "IV0001-NPXS01001-00"
}

func (s *server) nativeAcknowledge(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner, element string) {
	request, id, ok := readNativeTicket(w, r, signer)
	if !ok {
		return
	}
	if request.XMLName.Local != element || request.XMLName.Space != "" {
		http.Error(w, "invalid update", http.StatusBadRequest)
		return
	}
	var active bool
	err := s.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1 AND account_epoch=$2 AND status='active' AND online_id=$3)`, id.AccountID, id.Epoch, id.OnlineID).Scan(&active)
	if err != nil {
		http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
		return
	}
	if !active {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	writeNativeXML(w, struct {
		XMLName xml.Name
		Result  string `xml:"result,attr"`
	}{XMLName: xml.Name{Local: element}, Result: "00"})
}

func writeNativeProfile(w http.ResponseWriter, profile nativeProfile) {
	for len(profile.Name) > 48 {
		_, size := utf8.DecodeLastRuneInString(profile.Name)
		profile.Name = profile.Name[:len(profile.Name)-size]
	}
	writeNativeXML(w, profile)
}

func writeNativeXML(w http.ResponseWriter, value any) {
	body, err := xml.Marshal(value)
	if err != nil {
		http.Error(w, "could not encode response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	_, _ = w.Write(append([]byte(xml.Header), body...))
}
