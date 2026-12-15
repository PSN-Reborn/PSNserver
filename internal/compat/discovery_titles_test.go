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

func TestDiscoveryMaintenancePolicy(t *testing.T) {
	key := []byte("ranking-test-key-123")
	maintenance := true
	policy := func(_ *http.Request, title string) bool { return title == "NPWR00001_00" && !maintenance }
	mux := http.NewServeMux()
	RegisterRankingDiscoveryWithPolicy(mux, "ranking.example.invalid", key, policy, "NPWR00001_00")
	for _, state := range []bool{true, false, true} {
		maintenance = state
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/np/resource/title/NPWR00001_00/ranking/NPWR00001_00-ranking.xml", nil))
		want := `status="alive"`
		if state {
			want = `status="maintenance"`
		}
		if response.Code != 200 || !strings.Contains(response.Body.String(), want) {
			t.Fatalf("policy ignored: %s", response.Body.String())
		}
		_, body, _ := strings.Cut(response.Body.String(), "\n")
		if response.Body.String() != string(signResource([]byte(body), key)) {
			t.Fatal("policy invalidated signature")
		}
	}
}
