package server

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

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
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	var request struct {
		Ticket string `xml:"ticket"`
	}
	decoder := xml.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid profile request", http.StatusBadRequest)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(request.Ticket), ""))
	if err != nil {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	id, err := signer.Verify(raw, time.Now())
	if err != nil || (id.Service != "IV0001-NPXS01001_00" && id.Service != "IV0001-NPXS01001-00") {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	profile := nativeProfile{Result: "00", JID: id.OnlineID + "@us.np.np.playstation.net", Country: "us", Language1: "1", PTLP: "0"}
	err = s.db.QueryRow(r.Context(), `SELECT u.display_name, p.description FROM users u JOIN profiles p ON p.user_id=u.id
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
	for len(profile.Name) > 48 {
		_, size := utf8.DecodeLastRuneInString(profile.Name)
		profile.Name = profile.Name[:len(profile.Name)-size]
	}
	body, err := xml.Marshal(profile)
	if err != nil {
		http.Error(w, "could not encode profile", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	_, _ = w.Write(append([]byte(xml.Header), body...))
}
