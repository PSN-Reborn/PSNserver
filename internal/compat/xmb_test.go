package compat

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestXMBResources(t *testing.T) {
	mux := http.NewServeMux()
	RegisterXMBResources(mux)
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
		{"GET", "/networktest/trial.txt", 200},
		{"GET", "/update/ps3/list/US/ps3-updatelist.txt", 200},
		{"POST", "/nsx/log", 405},
		{"GET", "/nsx/view/unknown", 404},
		{"POST", "/nav/auth", 404},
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
