package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"time"
)

func (s *server) probeScore(ctx context.Context) string {
	state := s.registryAdmin
	if state == nil || s.cfg.RankingServiceHost == "" {
		return "registry_or_route_not_configured"
	}
	var title, board, key string
	state.mu.Lock()
	for id, services := range state.registry {
		if services.Ranking != nil {
			for b := range services.Ranking.Boards {
				title, board, key = id, b, services.Ranking.Passphrase
				break
			}
			if title != "" {
				break
			}
		}
	}
	state.mu.Unlock()
	if title == "" {
		return "no_configured_board"
	}
	payload, err := xml.Marshal(struct {
		XMLName xml.Name `xml:"ranking"`
		Title   string   `xml:"titleid"`
		Board   string   `xml:"board"`
	}{Title: title, Board: board})
	if err != nil {
		return "request_invalid"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+s.cfg.RankingServiceHost+"/ranking_view/func/get_board_info", strings.NewReader(string(payload)))
	if err != nil {
		return "route_invalid"
	}
	req.Header.Set("Content-Type", "text/xml")
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return "tls_or_request_failed"
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 16385))
	if err != nil || len(body) > 16384 || response.StatusCode != 200 {
		return "invalid_http_response"
	}
	return verifyScorePolicy(body, response.Header.Get("Sce-Np-Signature"), key)
}

func verifyScorePolicy(body []byte, signature, key string) string {
	secret, err := hex.DecodeString(key)
	if err != nil || len(secret) != 128 {
		return "invalid_local_key"
	}
	sig, err := hex.DecodeString(signature)
	if err != nil {
		return "invalid_signature"
	}
	mac := hmac.New(sha1.New, secret)
	mac.Write(body)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return "invalid_signature"
	}
	var result struct {
		XMLName xml.Name `xml:"ranking"`
		Result  string   `xml:"result,attr"`
		Rank    *uint32  `xml:"rank-limit"`
		Update  *uint32  `xml:"update-option"`
		Sort    *uint32  `xml:"sort-option"`
		Data    *uint32  `xml:"data-limit"`
		Size    *uint32  `xml:"size-limit"`
	}
	if xml.Unmarshal(body, &result) != nil || result.Result != "00" || result.Rank == nil || result.Update == nil || result.Sort == nil || result.Data == nil || result.Size == nil {
		return "invalid_policy_response"
	}
	return "signed_board_policy_verified_storage_not_tested"
}
