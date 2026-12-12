package compat

import (
	"context"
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

func TestNativeStartRegistration(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, &NativeTicketSigner{}, func(context.Context, string, string) (TicketIdentity, error) {
		t.Fatal("startReg must not authenticate an account")
		return TicketIdentity{}, nil
	})
	for _, test := range []struct {
		origin string
		form   string
		status int
		result string
	}{
		{"https://example.test", "", http.StatusOK, "\x00\x00\x00\x00\x00\x5f\x00\x3c" + strings.Repeat("\x00", 60)},
		{"https://example.test", "country=us&language=en&yob=1991&mob=4&dob=3", http.StatusOK, "\x00\x00\x00\x00\x00\x5f\x00\x3c" + strings.Repeat("\x00", 7) + "\x01" + strings.Repeat("\x00", 7) + "\x01" + strings.Repeat("\x00", 44)},
		{"https://example.test", "country=us&language=en&birth.yob=1991&birth.mob=4&birth.dob=3", http.StatusOK, "\x00\x00\x00\x00\x00\x5f\x00\x3c" + strings.Repeat("\x00", 7) + "\x01" + strings.Repeat("\x00", 7) + "\x01" + strings.Repeat("\x00", 44)},
		{"https://example.test", ".country=us&.language=en&.yob=1991&.mob=4&.dob=3", http.StatusOK, "\x00\x00\x00\x00\x00\x5f\x00\x3c" + strings.Repeat("\x00", 7) + "\x01" + strings.Repeat("\x00", 7) + "\x01" + strings.Repeat("\x00", 44)},
		{"https://example.test", "country=us&language=en&yob=1991&mob=2&dob=30", http.StatusOK, "\x00\x00\x00\x00\x00\x5f\x00\x3c" + strings.Repeat("\x00", 7) + "\x01" + strings.Repeat("\x00", 52)},
		{"https://example.test", "invalid=%", http.StatusOK, "\x00\x46\x00\x00"},
		{"http://example.test", "", http.StatusForbidden, "HTTPS required\n"},
	} {
		request := httptest.NewRequest("POST", test.origin+"/native/reg/startReg.action", strings.NewReader(test.form))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != test.status || response.Body.String() != test.result {
			t.Fatalf("startReg: status %d, body %x; want %d, %x", response.Code, response.Body.Bytes(), test.status, test.result)
		}
	}
}

func TestNativeRegistrationOptIn(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, &NativeTicketSigner{}, func(context.Context, string, string) (TicketIdentity, error) {
		t.Fatal("setOptIn must not authenticate an account")
		return TicketIdentity{}, nil
	})
	for _, test := range []struct{ form, reply string }{
		{"scexOptinFlag=false&affiliatesOptinFlag=true", "\x00\x00\x00\x00"},
		{"", "\x00\x00\x00\x00"},
		{"scexOptinFlag=invalid", "\x00\x46\x00\x00"},
	} {
		request := httptest.NewRequest(http.MethodPost, "https://example.test/native/reg/setOptIn.action", strings.NewReader(test.form))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Body.String() != test.reply {
			t.Fatalf("status %d, body %q", response.Code, response.Body.String())
		}
	}
}

func TestNativeRegistrationAddress(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, &NativeTicketSigner{}, func(context.Context, string, string) (TicketIdentity, error) {
		t.Fatal("setResAddr must not authenticate an account")
		return TicketIdentity{}, nil
	})
	for _, test := range []struct{ form, reply string }{
		{"address.1=Test+Street&address.city=Test+City&address.province=CA&address.postalCode=90001", "\x00\x00\x00\x00"},
		{"", "\x00\x46\x00\x00"},
		{"address.1=%ZZ", "\x00\x46\x00\x00"},
	} {
		request := httptest.NewRequest(http.MethodPost, "https://example.test/native/reg/setResAddr.action", strings.NewReader(test.form))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Body.String() != test.reply {
			t.Fatalf("status %d, body %q", response.Code, response.Body.String())
		}
	}
}

func TestNativeRegistrationProvinceList(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, &NativeTicketSigner{}, func(context.Context, string, string) (TicketIdentity, error) {
		t.Fatal("getProv must not authenticate an account")
		return TicketIdentity{}, nil
	})
	request := httptest.NewRequest(http.MethodPost, "https://example.test/native/reg/getProv.action", strings.NewReader("postalCode=00000"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	body := response.Body.String()
	first := "\x00\x37\x00\x55AL" + strings.Repeat("\x00", 63) +
		"\x00\x36\x00\x08Alabama\x00\x00\x01\x00\x04\x00\x3b\x00\x00"
	if response.Code != http.StatusOK || len(body) < 12 || body[:4] != "\x00\x00\x00\x00" ||
		body[8:12] != "\x00\x37\x00\x33" || !strings.HasPrefix(body[12:], first) {
		t.Fatalf("invalid province response: status %d, length %d", response.Code, len(body))
	}
}

func TestNativeRegistrationName(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, &NativeTicketSigner{}, func(context.Context, string, string) (TicketIdentity, error) {
		t.Fatal("setName must not authenticate an account")
		return TicketIdentity{}, nil
	})
	const fields = "account.firstName=Test&account.lastName=Player"
	for _, test := range []struct {
		form, reply string
	}{
		{fields, "\x00\x00\x00\x00"},
		{fields + "&account.gender=m", "\x00\x00\x00\x00"},
		{"account.firstName=Test", "\x00\x46\x00\x00"},
	} {
		request := httptest.NewRequest(http.MethodPost, "https://example.test/native/reg/setName.action", strings.NewReader(test.form))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Body.String() != test.reply {
			t.Fatalf("form %q: status %d, body %q", test.form, response.Code, response.Body.String())
		}
	}
}

func TestNativeRegistrationCredentials(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, &NativeTicketSigner{}, func(context.Context, string, string) (TicketIdentity, error) {
		t.Fatal("setCred must not authenticate an account")
		return TicketIdentity{}, nil
	})
	const endpoint = "://example.test/native/reg/setCred.action"
	const form = "account.loginName=xmb%40example.test&account.password=TestPassword123&account.securityQuestion=1&account.securityAnswer=Example"
	for _, test := range []struct {
		name, scheme, form, reply string
		status                    int
	}{
		{"valid", "https", form, "\x00\x00\x00\x00", http.StatusOK},
		{"missing fields", "https", "account.loginName=xmb%40example.test", "\x00\x46\x00\x00", http.StatusOK},
		{"duplicate question", "https", form + "&account.securityQuestion=2", "\x00\x46\x00\x00", http.StatusOK},
		{"plaintext", "http", form, "HTTPS required\n", http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.scheme+endpoint, strings.NewReader(test.form))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.status || response.Body.String() != test.reply {
				t.Fatalf("status %d, body %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestNativeSecurityQuestions(t *testing.T) {
	mux := http.NewServeMux()
	RegisterNative(mux, &NativeTicketSigner{}, func(context.Context, string, string) (TicketIdentity, error) {
		t.Fatal("getSecQ must not authenticate an account")
		return TicketIdentity{}, nil
	})
	const path = "/native/reg/getSecQ.action"
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "https://example.test"+path, nil))
	const expected = "\x00\x00\x00\x00\x00\x01\x00\x91\x00\x61\x00\x03" +
		"\x00\x61\x00\x2d\x00\x00\x00\x01\x00\x60\x00\x25What was the name of your first pet?\x00" +
		"\x00\x61\x00\x30\x00\x00\x00\x02\x00\x60\x00\x28What was the name of your first school?\x00" +
		"\x00\x61\x00\x24\x00\x00\x00\x03\x00\x60\x00\x1cIn what city were you born?\x00"
	if response.Code != http.StatusOK || response.Body.String() != expected {
		t.Fatalf("getSecQ: status %d, body %x", response.Code, response.Body.Bytes())
	}
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "http://example.test"+path, nil))
	if response.Code != http.StatusForbidden {
		t.Fatalf("getSecQ over HTTP: status %d", response.Code)
	}
}

func TestXMBRegistrationNotice(t *testing.T) {
	mux := http.NewServeMux()
	RegisterXMBResources(mux)
	const base = "https://example.test/ps3-eula/psn/"
	for _, test := range []struct {
		file string
		text string
	}{
		{"us_tosua_en.html", "independent compatibility service"},
		{"us_privacy_en.html", "PSN Reborn Test Data Notice"},
		{"gb_tosua_privacy_en.html", "PSN Reborn Test Data Notice"},
	} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", base+test.file, nil))
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(response.Body.String(), test.text) {
			t.Fatalf("get %s: status %d, body %q", test.file, response.Code, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", base+"unknown.html", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown registration notice: status %d", response.Code)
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
