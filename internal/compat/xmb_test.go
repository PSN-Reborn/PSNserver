package compat

import (
	"encoding/binary"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestXMBResources(t *testing.T) {
	mux := http.NewServeMux()
	RegisterXMBResources(mux)
	RegisterNative(mux, nil, nil)
	for _, test := range []struct {
		method string
		path   string
		status int
	}{
		{"GET", "/np/resource/basic/ttl.xml", 200},
		{"HEAD", "/np/resource/basic/ttl.xml", 200},
		{"POST", "/np/resource/basic/ttl.xml", 405},
		{"GET", "/nsx/log", 200},
		{"HEAD", "/nsx/sec/R9MD3C3K", 200},
		{"POST", "/nsx/log", 405},
		{"GET", "/nsx/view/unknown", 404},
		{"GET", "/nsx/view/c/NSXVID/NSXWSV-PN.P3.US-COLUMN_FRIEND.xml", 404},
		{"POST", "/native/unknown/getCountries.action", 404},
	} {
		t.Run(test.method+test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.status {
				t.Fatalf("status %d, want %d", response.Code, test.status)
			}
			if test.status != http.StatusOK {
				return
			}
			if test.path != "/np/resource/basic/ttl.xml" {
				if response.Body.Len() != 0 || response.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("unexpected telemetry acknowledgement")
				}
				return
			}
			if response.Header().Get("Content-Type") != "text/xml; charset=utf-8" || response.Header().Get("Content-Length") != strconv.Itoa(len(xmbTTL)) {
				t.Fatalf("unexpected resource headers: %v", response.Header())
			}
			if test.method == http.MethodHead {
				if response.Body.Len() != 0 {
					t.Fatal("HEAD returned a body")
				}
				return
			}
			var ttl struct {
				XMLName   xml.Name `xml:"param"`
				Interval0 int      `xml:"interval0"`
				Interval1 int      `xml:"interval1"`
				Interval2 int      `xml:"interval2"`
			}
			if err := xml.Unmarshal(response.Body.Bytes(), &ttl); err != nil {
				t.Fatal(err)
			}
			if ttl.Interval0 != 864000 || ttl.Interval1 != 864000 || ttl.Interval2 != 864000 {
				t.Fatalf("unexpected TTL: %+v", ttl)
			}
		})
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/networktest/trial.txt", nil))
	if response.Code != http.StatusOK || response.Body.String() != "OK\n" {
		t.Fatalf("network trial: %d %q", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/nsx/view/c/NSXVID/NSXVID-PN.P3.US-REGLINK.xml", nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/xml; charset=utf-8" {
		t.Fatalf("NSXVID response: %d %v", response.Code, response.Header())
	}
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/nsx/view/c/NSXWSV/NSXWSV-PN.P3.US-COLUMN_FRIEND.xml", nil))
	if response.Code != http.StatusOK || response.Body.Len() == 0 {
		t.Fatalf("NSXWSV response: %d", response.Code)
	}
}

func TestNativeCountryList(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, nil, nil)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "/native/reg/getCountries.action", nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("unexpected native response: %d %v", response.Code, response.Header())
	}
	// Result header and list framing. Detailed field parsing belongs to native
	// protocol tests once account binding is connected.
	if body := response.Body.Bytes(); len(body) < 12 || string(body[:4]) != "\x00\x00\x00\x00" || body[4] != 0 || body[5] != 1 {
		limit := len(body)
		if limit > 24 {
			limit = 24
		}
		t.Fatalf("unexpected country framing: %x", body[:limit])
	}
}

func TestXMBNetworkProbes(t *testing.T) {
	mux := http.NewServeMux()
	RegisterXMBResources(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/networktest/get_2m", nil))
	if response.Code != http.StatusOK || response.Body.Len() != 2<<20 || response.Header().Get("Content-Length") != "2097152" {
		t.Fatalf("download probe: status %d, bytes %d", response.Code, response.Body.Len())
	}
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "/networktest/post_128", strings.NewReader(strings.Repeat("x", 128))))
	if response.Code != http.StatusOK || response.Body.Len() != 0 {
		t.Fatalf("upload probe: status %d, bytes %d", response.Code, response.Body.Len())
	}
}

func TestClockTicket(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, nil, nil)
	request := httptest.NewRequest("POST", "/nav/auth", strings.NewReader("type=0&serviceid=SCEI-0"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	start := time.Now().UnixMilli()
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("X-I-5-Status") != "OK" || response.Header().Get("Content-Type") != "application/x-i-5-ticket" {
		t.Fatalf("clock ticket response: %d %v", response.Code, response.Header())
	}
	body := response.Body.Bytes()
	if len(body) != 272 || string(body[:6]) != "@\x00\x00\x00\x30\x00" {
		t.Fatalf("invalid clock ticket framing: %x", body)
	}
	issued := int64(binary.BigEndian.Uint64(body[46:54]))
	if issued < start || issued > time.Now().UnixMilli() {
		t.Fatalf("unexpected timestamp: %d", issued)
	}
	request = httptest.NewRequest("POST", "/nav/auth", strings.NewReader("type=0&serviceid=other"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("X-I-5-Status") != "NG; reason=01" || response.Body.Len() != 0 {
		t.Fatalf("unexpected unsupported service response: %d %v", response.Code, response.Header())
	}
}

