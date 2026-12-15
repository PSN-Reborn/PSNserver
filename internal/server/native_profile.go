package server

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

var nativeProfileDomain = regexp.MustCompile(`^[a-z]{2}\.np\.(np|community)\.playstation\.net$`)

const nativeDefaultAvatarPath = "/np/resource/basic/ps3-avatar.png"

func nativeStockAvatarURL(id int32) string {
	const cdn = "https://static-resource.np.community.playstation.net/avatar_m/"
	// The picker uses its own IDs, distinct from some CDN filenames.
	// The 2000 series mixes publishers and includes gaps.
	switch {
	case id >= 101 && id <= 140:
		return fmt.Sprintf(cdn+"WWS_A/A%04d_m.png", id-100)
	case id >= 201 && id <= 240:
		return fmt.Sprintf(cdn+"WWS_E/E%04d_m.png", id-200)
	case id >= 301 && id <= 383:
		return fmt.Sprintf(cdn+"SCEI/I%04d_m.png", id-300)
	case id >= 1000 && id <= 1009:
		return fmt.Sprintf(cdn+"3RD/%d_m.png", id+29000)
	case id >= 2000 && id <= 2013,
		id >= 2027 && id <= 2029,
		id == 2031,
		id >= 2071 && id <= 2082,
		id >= 2103 && id <= 2105,
		id >= 2114 && id <= 2119:
		return fmt.Sprintf(cdn+"WWS_A/A%04d_m.png", id)
	case id >= 1 && id <= 50,
		id >= 2014 && id <= 2015,
		id == 2026 || id == 2030,
		id >= 2032 && id <= 2041,
		id >= 2043 && id <= 2056,
		id >= 2058 && id <= 2070,
		id >= 2083 && id <= 2088,
		id >= 2094 && id <= 2095:
		return fmt.Sprintf(cdn+"WWS_J/J%04d_m.png", id)
	case id >= 2089 && id <= 2093,
		id >= 2096 && id <= 2102,
		id >= 2106 && id <= 2113:
		return fmt.Sprintf(cdn+"WWS_E/E%04d_m.png", id)
	default:
		return ""
	}
}

func loadNativeDefaultAvatar(path string) (http.HandlerFunc, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open native PS3 avatar: %w", err)
	}
	defer file.Close()
	const maxAvatarSize = 128 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxAvatarSize+1))
	if err != nil {
		return nil, fmt.Errorf("read native PS3 avatar: %w", err)
	}
	image, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || len(data) > maxAvatarSize || image.Width != 128 || image.Height != 128 {
		return nil, errors.New("native PS3 avatar must be a 128x128 PNG no larger than 128 KiB")
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeContent(w, r, "ps3-avatar.png", time.Time{}, bytes.NewReader(data))
	}, nil
}

type nativeXMLRequest struct {
	XMLName     xml.Name
	Ticket      string                `xml:"ticket"`
	JID         string                `xml:"jid"`
	OnlineID    string                `xml:"online-id"`
	Trophies    []nativeTrophySet     `xml:"list>info"`
	TrophyStart int                   `xml:"start"`
	TrophyMax   int                   `xml:"max"`
	Reports     []nativeMessageReport `xml:"report"`
	About       *string               `xml:"aboutme"`
	Language1   *string               `xml:"language1"`
	Language2   *string               `xml:"language2"`
	Language3   *string               `xml:"language3"`
	CardColor   *string               `xml:"ucbgp"`
	Avatar      struct {
		ID *string `xml:"id,attr"`
	} `xml:"avatar"`
}

type nativeProfileAvatar struct {
	URL string `xml:",chardata"`
	ID  *int32 `xml:"id,attr,omitempty"`
}

type nativeProfile struct {
	XMLName   xml.Name            `xml:"profile"`
	Result    string              `xml:"result,attr"`
	JID       string              `xml:"jid"`
	Name      string              `xml:"onlinename"`
	Country   string              `xml:"country"`
	Language1 string              `xml:"language1"`
	Language2 string              `xml:"language2"`
	Language3 string              `xml:"language3"`
	About     string              `xml:"aboutme"`
	Avatar    nativeProfileAvatar `xml:"avatarurl"`
	AvatarID  *int32              `xml:"-"`
	CardColor string              `xml:"ucbgp,omitempty"`
	PTLP      string              `xml:"ptlp"`
	PlusIcon  uint8               `xml:"plusicon"`
}

func (s *server) nativeSelfProfile(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner) {
	_, id, ok := readNativeTicket(w, r, signer)
	if !ok {
		return
	}
	s.nativeSelfProfileResponse(w, r, id)
}

func (s *server) nativeSelfProfileResponse(w http.ResponseWriter, r *http.Request, id compat.TicketIdentity) {
	profile := nativeProfile{Result: "00", JID: id.OnlineID + "@us.np.np.playstation.net", Country: "us", Language1: "1", PTLP: "0"}
	err := s.db.QueryRow(r.Context(), `SELECT u.display_name, p.description, p.native_language1::text,
		coalesce(p.native_language2::text, ''), coalesce(p.native_language3::text, ''), p.native_avatar_id,
		coalesce(p.native_card_color, ''), CASE WHEN p.plus_badge THEN 1 ELSE 0 END FROM users u JOIN profiles p ON p.user_id=u.id
		WHERE u.id=$1 AND u.account_epoch=$2 AND u.status='active' AND u.online_id=$3`, id.AccountID, id.Epoch, id.OnlineID).
		Scan(&profile.Name, &profile.About, &profile.Language1, &profile.Language2, &profile.Language3, &profile.AvatarID, &profile.CardColor, &profile.PlusIcon)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	s.writeNativeProfile(w, profile)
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
	err := s.db.QueryRow(r.Context(), `SELECT u.display_name, p.description, p.native_language1::text,
		coalesce(p.native_language2::text, ''), coalesce(p.native_language3::text, ''), p.native_avatar_id,
		coalesce(p.native_card_color, ''), CASE WHEN p.plus_badge THEN 1 ELSE 0 END FROM users u JOIN profiles p ON p.user_id=u.id
		WHERE u.online_id_normalized=$1 AND u.status='active' AND p.privacy='public'`, strings.ToLower(name)).
		Scan(&profile.Name, &profile.About, &profile.Language1, &profile.Language2, &profile.Language3, &profile.AvatarID, &profile.CardColor, &profile.PlusIcon)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	s.writeNativeProfile(w, profile)
}

func (s *server) nativeSearchJID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	request, ok := readNativeXML(w, r, 4<<10)
	if !ok {
		return
	}
	if request.XMLName != (xml.Name{Local: "searchjid"}) || !onlineIDPattern.MatchString(request.OnlineID) {
		http.Error(w, "invalid Online ID", http.StatusBadRequest)
		return
	}
	result := struct {
		XMLName xml.Name `xml:"searchjid"`
		Result  string   `xml:"result,attr"`
		JID     string   `xml:"jid,omitempty"`
	}{Result: "00"}
	var name string
	err := s.db.QueryRow(r.Context(), `SELECT online_id FROM users WHERE online_id_normalized=$1 AND status='active'`, strings.ToLower(request.OnlineID)).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		result.Result = "01"
	} else if err != nil {
		http.Error(w, "lookup unavailable", http.StatusServiceUnavailable)
		return
	} else {
		result.JID = name + "@us.np.np.playstation.net"
	}
	writeNativeXML(w, result)
}

func (s *server) nativeUpdateSelfProfile(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner) {
	request, id, ok := readNativeTicket(w, r, signer)
	if !ok {
		return
	}
	if request.XMLName != (xml.Name{Local: "profile"}) || request.About != nil && len(*request.About) > 63 {
		http.Error(w, "invalid profile update", http.StatusBadRequest)
		return
	}
	var avatarID *int32
	if request.Avatar.ID != nil {
		value, err := strconv.ParseInt(*request.Avatar.ID, 10, 32)
		avatar := int32(value)
		if err != nil || nativeStockAvatarURL(avatar) == "" {
			http.Error(w, "unknown stock avatar", http.StatusBadRequest)
			return
		}
		avatarID = &avatar
	}
	var cardColor *string
	if request.CardColor != nil {
		value, err := strconv.ParseUint(*request.CardColor, 16, 64)
		if err != nil || len(*request.CardColor) != 16 {
			http.Error(w, "invalid profile card color", http.StatusBadRequest)
			return
		}
		color := fmt.Sprintf("%016x", value)
		cardColor = &color
	}
	for index, language := range []*string{request.Language1, request.Language2, request.Language3} {
		if language == nil || index > 0 && *language == "" {
			continue
		}
		value, err := strconv.Atoi(*language)
		if err != nil || value < 0 || value > 99 || strings.ContainsAny(*language, "+-") {
			http.Error(w, "invalid profile language", http.StatusBadRequest)
			return
		}
	}
	// Lock the account row to serialize profile changes with account revocation.
	profile := nativeProfile{Result: "00", JID: id.OnlineID + "@us.np.np.playstation.net", Country: "us", PTLP: "0"}
	err := s.db.QueryRow(r.Context(), `WITH account AS (
		SELECT id, display_name FROM users WHERE id=$1 AND account_epoch=$2 AND status='active' AND online_id=$3 FOR UPDATE
	) UPDATE profiles p SET description=coalesce($4,p.description),
		native_language1=coalesce($5::text::smallint,p.native_language1),
		native_language2=CASE WHEN $6::text IS NULL THEN p.native_language2 ELSE nullif($6,'')::smallint END,
		native_language3=CASE WHEN $7::text IS NULL THEN p.native_language3 ELSE nullif($7,'')::smallint END,
		native_avatar_id=coalesce($8,p.native_avatar_id),
		native_card_color=coalesce($9,p.native_card_color),
		updated_at=now() FROM account WHERE p.user_id=account.id
		RETURNING account.display_name, p.description, p.native_language1::text,
		coalesce(p.native_language2::text,''), coalesce(p.native_language3::text,''), p.native_avatar_id, coalesce(p.native_card_color,''),
		CASE WHEN p.plus_badge THEN 1 ELSE 0 END`,
		id.AccountID, id.Epoch, id.OnlineID, request.About, request.Language1, request.Language2, request.Language3, avatarID, cardColor).
		Scan(&profile.Name, &profile.About, &profile.Language1, &profile.Language2, &profile.Language3, &profile.AvatarID, &profile.CardColor, &profile.PlusIcon)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	s.writeNativeProfile(w, profile)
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
	if r.URL.Path == "/basic_view/sec/get_self_profile" || r.URL.Path == "/basic_update/sec/update_self_profile" {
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

func (s *server) writeNativeProfile(w http.ResponseWriter, profile nativeProfile) {
	if s.cfg.NativeAvatarPath != "" {
		profile.Avatar.URL = "https://" + s.cfg.NativeProfileHost + nativeDefaultAvatarPath
	}
	if profile.AvatarID != nil {
		if url := nativeStockAvatarURL(*profile.AvatarID); url != "" {
			profile.Avatar = nativeProfileAvatar{URL: url, ID: profile.AvatarID}
		}
	}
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
