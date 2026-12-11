package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONBoundary(t *testing.T) {
	for _, test := range []struct {
		name        string
		contentType string
		body        string
		want        int
	}{
		{name: "wrong media", contentType: "text/plain", body: `{}`, want: 415},
		{name: "unknown field", contentType: "application/json", body: `{"unexpected":true}`, want: 400},
		{name: "trailing value", contentType: "application/json", body: `{} {}`, want: 400},
		{name: "malformed", contentType: "application/json", body: `{`, want: 400},
		{name: "oversized", contentType: "application/json", body: `{"value":"` + strings.Repeat("a", 1<<20) + `"}`, want: 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := requestLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Value string `json:"value"`
				}
				if decodeJSON(w, r, &request) {
					w.WriteHeader(http.StatusNoContent)
				}
			}))
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("got %d want %d", response.Code, test.want)
			}
		})
	}
}
