package compat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSharedDiscoveryTitleIsolation(t *testing.T) {
	key := []byte("ranking-test-key-123")
	mux := http.NewServeMux()
	RegisterDiscoveryResources(mux, nil, key, "", "matching.example.invalid", 3478, "NPWR00001_00", "NPWR00002_00")
	RegisterRankingDiscovery(mux, "ranking.example.invalid", key, "NPWR00002_00")
	for _, tc := range []struct{ title, service, status string }{
		{"NPWR00001_00", "matching", "alive"},
		{"NPWR00002_00", "matching", "alive"},
		{"NPWR00002_00", "ranking", "alive"},
		{"NPWR00001_00", "ranking", "maintenance"},
		{"NPWR05636_00", "matching", "maintenance"},
		{"NPWR05636_00", "ranking", "maintenance"},
	} {
		path := "/np/resource/title/" + tc.title + "/" + tc.service + "/" + tc.title + "-" + tc.service + ".xml"
		r := httptest.NewRecorder()
		mux.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		_, body, found := strings.Cut(r.Body.String(), "\n")
		if r.Code != http.StatusOK || !found || !strings.Contains(body, `status="`+tc.status+`" titleid="`+tc.title+`"`) {
			t.Fatalf("%s: HTTP %d %q", path, r.Code, r.Body.String())
		}
		if r.Body.String() != string(signResource([]byte(body), key)) {
			t.Fatalf("%s: invalid signature", path)
		}
	}
}
