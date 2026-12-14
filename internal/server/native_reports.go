package server

import (
	"encoding/xml"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
)

type nativeMessageReport struct {
	Category  string `xml:"category,attr"`
	MessageID string `xml:"messageid"`
	Reason    string `xml:"reason"`
}

func (s *server) nativeReportMessage(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner) {
	request, identity, ok := readNativeTicket(w, r, signer)
	if !ok {
		return
	}
	if request.XMLName != (xml.Name{Local: "npgrief"}) || len(request.Reports) != 1 {
		http.Error(w, "invalid report", http.StatusBadRequest)
		return
	}
	report := request.Reports[0]
	messageID, err := strconv.ParseInt(strings.TrimSpace(report.MessageID), 10, 64)
	reason := strings.TrimSpace(report.Reason)
	if err != nil || messageID <= 0 || report.Category != "IM" || reason == "" || len(reason) > 128 || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		http.Error(w, "invalid report", http.StatusBadRequest)
		return
	}

	// Use the stored message and its recipient. Client-supplied sender, date,
	// body and attachment are not evidence of what was delivered.
	var accountActive, messageFound bool
	err = s.db.QueryRow(r.Context(), `WITH reporter AS (
		SELECT id FROM users WHERE id=$1 AND account_epoch=$2 AND status='active' AND online_id=$3
	), reportable AS (
		SELECT m.id FROM messages m JOIN reporter r ON r.id=m.recipient_id WHERE m.id=$4
	), stored AS (
		INSERT INTO native_message_reports (message_id, reason)
		SELECT id, $5 FROM reportable ON CONFLICT (message_id) DO NOTHING
	) SELECT EXISTS (SELECT 1 FROM reporter), EXISTS (SELECT 1 FROM reportable)`,
		identity.AccountID, identity.Epoch, identity.OnlineID, messageID, reason).Scan(&accountActive, &messageFound)
	if err != nil {
		http.Error(w, "report service unavailable", http.StatusServiceUnavailable)
		return
	}
	if !accountActive {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	if !messageFound {
		http.NotFound(w, r)
		return
	}
	writeNativeXML(w, struct {
		XMLName xml.Name `xml:"npgrief"`
		Result  string   `xml:"result"`
	}{Result: "00"})
}
