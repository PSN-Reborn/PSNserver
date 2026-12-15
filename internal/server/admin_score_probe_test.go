package server

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"strings"
	"testing"
)

func TestScorePolicyProbe(t *testing.T) {
	key := strings.Repeat("ab", 128)
	secret, _ := hex.DecodeString(key)
	body := []byte(`<ranking result="00"><rank-limit>100</rank-limit><update-option>0</update-option><sort-option>1</sort-option><data-limit>10</data-limit><size-limit>1000</size-limit></ranking>`)
	sign := func(b []byte) string {
		mac := hmac.New(sha1.New, secret)
		mac.Write(b)
		return hex.EncodeToString(mac.Sum(nil))
	}
	if got := verifyScorePolicy(body, sign(body), key); got != "signed_board_policy_verified_storage_not_tested" {
		t.Fatal(got)
	}
	if got := verifyScorePolicy(body, "00", key); got != "invalid_signature" {
		t.Fatal(got)
	}
	bad := []byte(`<ranking result="00"/>`)
	if got := verifyScorePolicy(bad, sign(bad), key); got != "invalid_policy_response" {
		t.Fatal(got)
	}
}
