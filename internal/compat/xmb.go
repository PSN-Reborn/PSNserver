package compat

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const xmbTTL = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<param><interval0>864000</interval0><interval1>864000</interval1><interval2>864000</interval2></param>"

func signResource(body, key []byte) []byte {
	padded := make([]byte, (len(body)+63)&^63)
	copy(padded, body)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(padded)
	return append([]byte(fmt.Sprintf("<!--Sce-Np-Signature: %x-->\n", mac.Sum(nil))), body...)
}

var nsxVID = regexp.MustCompile(`^NSXVID-PN\.P3\.([A-Za-z]{2}|[0-9]{4})-(REGLINK|REGTOP|GLOBAL|LEGALTEXT|EMAILVERIFY|PLUSICON)[0-9]*(?:\.xml)?$`)
var nsxWSV = regexp.MustCompile(`^NSXWSV-PN\.P3\.(?:(?:GAME|VIDEO)\.)?([A-Za-z]{2})-(?:XMB_)?(WHATSNEW|BILLBOARD|TV_INSTALL|COLUMN_(?:MUSIC|VIDEO|TV|GAME|PSN|PHOTO|NETWORK|FRIEND|USERS|SETTINGS))[0-9]*(?:\.xml)?$`)
var nsxKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var matchingTitle = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}_[0-9]{2}$`)
var updateHost = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}(?::[0-9]{1,5})?$`)

type nsxDocument struct {
	XMLName xml.Name `xml:"nsx"`
	Version string   `xml:"ver,attr,omitempty"`
	Rev     string   `xml:"rev,attr"`
	LTID    string   `xml:"lt-id,attr,omitempty"`
	Anno    string   `xml:"anno,attr"`
	Space   nsxSpace `xml:"spc"`
}

type nsxSpace struct {
	ID        string        `xml:"id,attr"`
	Repeat    string        `xml:"rep,attr,omitempty"`
	Multi     string        `xml:"multi,attr,omitempty"`
	Anno      string        `xml:"anno,attr,omitempty"`
	Materials []nsxMaterial `xml:"mtrl"`
}

func RegisterXMBResources(mux *http.ServeMux) {
	RegisterXMBResourcesWithKey(mux, nil)
}

func RegisterXMBResourcesWithKey(mux *http.ServeMux, basicKey []byte) {
	RegisterXMBResourcesWithNews(mux, basicKey, nil)
}

func RegisterXMBResourcesWithNews(mux *http.ServeMux, basicKey []byte, news WhatsNewSource) {
	mux.HandleFunc("GET /np/resource/basic/ttl.xml", func(w http.ResponseWriter, r *http.Request) { serveTTL(w, r, basicKey) })
	mux.HandleFunc("GET /update/ps3/list/{region}/ps3-updatelist.txt", serveUpdateList)
	mux.HandleFunc("GET /networktest/get_2m", serveTwoMB)
	mux.HandleFunc("POST /networktest/post", serveNetworkPost)
	mux.HandleFunc("POST /networktest/post_128", serveNetworkPost)
	mux.HandleFunc("GET /networktest/trial.txt", serveTrial)
	mux.HandleFunc("GET /nsx/log", acknowledgeTelemetry)
	mux.HandleFunc("GET /nsx/sec/R9MD3C3K", acknowledgeTelemetry)
	for _, path := range []string{"/nsx/view/c/{category}/{file}", "/nsx/view/{key}/c/{category}/{file}", "/nsx/sec/{key}/c/{category}/{file}"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { serveNSX(w, r, news) })
	}
	mux.HandleFunc("GET /np/resource/basic/avatar.xml", serveAvatarCatalog)
	registerWhatsNew(mux)
	mux.HandleFunc("GET /ps3-eula/psn/{file}", serveRegistrationNotice)
}

func serveAvatarCatalog(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	// No premium avatars are offered by this service. Built-in avatars are local.
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "max-age=300")
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, xml.Header+`<nsx ver="1.0" rev="1"><spc id="premium-avatar" multi="o"/></nsx>`)
	}
}

func serveRegistrationNotice(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	const terms = `<h2>PSN Reborn Test Service</h2><p>PSN Reborn is an independent compatibility service. It is not affiliated with Sony Interactive Entertainment or the official PlayStation Network.</p><p>This registration flow is for testing. Use a test account and a unique password. Do not enter Sony account credentials, payment details, or real personal details in this wizard.</p>`
	const privacy = `<h2>PSN Reborn Test Data Notice</h2><p>The test service processes registration and sign-in requests and stores account data needed to operate test accounts. Server logs can include IP addresses and request paths.</p><p>Use non-personal test values and an email address you control. Do not reuse passwords or answers from other accounts.</p>`
	file := r.PathValue("file")
	var content string
	switch file {
	case "us_tosua_en.html", "gb_tosua_en.html":
		content = terms
	case "us_privacy_en.html", "gb_privacy_en.html":
		content = privacy
	case "us_tosua_privacy_en.html", "gb_tosua_privacy_en.html":
		content = terms + privacy
	default:
		http.NotFound(w, r)
		return
	}
	body := `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8" /><title>PSN Reborn Test Service</title></head><body><div id="container"><div id="main">` + content + `</div></div></body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func RegisterDiscoveryResources(mux *http.ServeMux, trophyKey, matchingKey []byte, trophyHost, matchingHost string, matchingPort uint16, titles ...string) {
	RegisterDiscoveryResourcesWithPolicy(mux, trophyKey, matchingKey, trophyHost, matchingHost, matchingPort, nil, titles...)
}

func RegisterDiscoveryResourcesWithPolicy(mux *http.ServeMux, trophyKey, matchingKey []byte, trophyHost, matchingHost string, matchingPort uint16, available func(*http.Request, string) bool, titles ...string) {
	enabledTitles := discoveryTitles(titles)
	trophy := `<?xml version="1.0" encoding="UTF-8"?><nptrophy status="maintenance"><interval>60</interval></nptrophy>`
	if trophyHost != "" {
		var host strings.Builder
		_ = xml.EscapeText(&host, []byte(trophyHost))
		trophy = `<?xml version="1.0" encoding="UTF-8"?><nptrophy status="alive"><trophy-fqdn>` + host.String() + `</trophy-fqdn><interval>60</interval></nptrophy>`
	}
	mux.HandleFunc("GET /np/resource/trophy/trophy-status.xml", func(w http.ResponseWriter, r *http.Request) {
		writeSignedResource(w, r, trophyKey, trophy)
	})
	mux.HandleFunc("GET /np/resource/title/{title}/matching/{resource}", func(w http.ResponseWriter, r *http.Request) {
		title := r.PathValue("title")
		if !matchingTitle.MatchString(title) || r.PathValue("resource") != title+"-matching.xml" {
			http.NotFound(w, r)
			return
		}
		const declaration = `<?xml version="1.0" encoding="UTF-8"?>`
		document := declaration + `<matching2 status="maintenance" titleid="` + title + `"/>`
		if enabledTitles[title] && matchingHost != "" && matchingPort != 0 && (available == nil || available(r, title)) {
			var host strings.Builder
			_ = xml.EscapeText(&host, []byte(matchingHost))
			document = declaration + `<matching2 status="alive" titleid="` + title + `">` +
				`<agent-fqdn id="1" status="alive" port="` + strconv.Itoa(int(matchingPort)) + `">` + host.String() +
				`</agent-fqdn></matching2>`
		}
		writeSignedResource(w, r, matchingKey, document)
	})
}

func RegisterReportDiscovery(mux *http.ServeMux, host string, key []byte) {
	var escapedHost strings.Builder
	_ = xml.EscapeText(&escapedHost, []byte(host))
	document := xml.Header + `<npreport status="alive"><report-fqdn>` + escapedHost.String() + `</report-fqdn></npreport>`
	mux.HandleFunc("GET /np/resource/report/report-status.xml", func(w http.ResponseWriter, r *http.Request) {
		writeSignedResource(w, r, key, document)
	})
}

func RegisterRankingDiscovery(mux *http.ServeMux, host string, key []byte, titles ...string) {
	RegisterRankingDiscoveryWithPolicy(mux, host, key, nil, titles...)
}

func RegisterRankingDiscoveryWithPolicy(mux *http.ServeMux, host string, key []byte, available func(*http.Request, string) bool, titles ...string) {
	enabledTitles := discoveryTitles(titles)
	var escapedHost strings.Builder
	_ = xml.EscapeText(&escapedHost, []byte(host))
	mux.HandleFunc("GET /np/resource/title/{title}/ranking/{resource}", func(w http.ResponseWriter, r *http.Request) {
		title := r.PathValue("title")
		if !matchingTitle.MatchString(title) || r.PathValue("resource") != title+"-ranking.xml" {
			http.NotFound(w, r)
			return
		}
		const declaration = `<?xml version="1.0" encoding="UTF-8"?>`
		document := declaration + `<ranking status="maintenance" titleid="` + title + `"/>`
		if enabledTitles[title] && host != "" && (available == nil || available(r, title)) {
			document = declaration + `<ranking status="alive" titleid="` + title + `">` +
				`<record-fqdn>` + escapedHost.String() + `</record-fqdn>` +
				`<view-fqdn>` + escapedHost.String() + `</view-fqdn></ranking>`
		}
		writeSignedResource(w, r, key, document)
	})
}

func discoveryTitles(titles []string) map[string]bool {
	if titles == nil {
		titles = []string{"NPWR05636_00"}
	}
	enabled := make(map[string]bool, len(titles))
	for _, title := range titles {
		if matchingTitle.MatchString(title) {
			enabled[title] = true
		}
	}
	return enabled
}

func RegisterSearchDiscovery(mux *http.ServeMux, host string, basicKey []byte) {
	var escapedHost strings.Builder
	_ = xml.EscapeText(&escapedHost, []byte(host))
	mux.HandleFunc("GET /np/resource/basic/searchjid.xml", func(w http.ResponseWriter, r *http.Request) {
		document := `<?xml version="1.0" encoding="UTF-8"?><searchjid><searchjid-fqdn>` + escapedHost.String() + `</searchjid-fqdn></searchjid>`
		body := []byte(document)
		if len(basicKey) == 20 {
			body = signResource(body, basicKey)
		}
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		if r.Method != http.MethodHead {
			_, _ = w.Write(body)
		}
	})
}

func writeSignedResource(w http.ResponseWriter, r *http.Request, key []byte, document string) {
	if len(key) != 20 {
		http.Error(w, "resource signing unavailable", http.StatusServiceUnavailable)
		return
	}
	body := signResource([]byte(document), key)
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func serveTTL(w http.ResponseWriter, r *http.Request, key []byte) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "max-age=3600")
	body := []byte(xmbTTL)
	if len(key) == 20 {
		body = signResource(body, key)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func serveUpdateList(w http.ResponseWriter, r *http.Request) {
	if !updateHost.MatchString(r.Host) {
		http.Error(w, "invalid update host", http.StatusBadRequest)
		return
	}
	var body strings.Builder
	body.WriteString("# PSN Reborn PS3 update list\n")
	tail := ";ImageVersion=00000001;SystemSoftwareVersion=4.93;CDN=http://" + r.Host + "/update/ps3/image/;CDN_Timeout=30\n"
	for d := 0; d < 256; d++ {
		fmt.Fprintf(&body, "Dest=%02x%s", d, tail)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body.String())
	}
}

func serveTwoMB(w http.ResponseWriter, r *http.Request) {
	const size = 2 << 20
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(size))
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	var chunk [32 << 10]byte
	for offset := 0; offset < size; offset += len(chunk) {
		for index := range chunk {
			chunk[index] = byte((offset + index) % 251)
		}
		if _, err := w.Write(chunk[:]); err != nil {
			return
		}
	}
}

func serveNetworkPost(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, 1<<20)); err != nil {
		http.Error(w, "invalid network probe body", http.StatusBadRequest)
	}
}

func serveTrial(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", "3")
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, "OK\n")
	}
}

func serveNSX(w http.ResponseWriter, r *http.Request, news WhatsNewSource) {
	if key := r.PathValue("key"); key != "" && !nsxKey.MatchString(key) {
		http.NotFound(w, r)
		return
	}
	file := r.PathValue("file")
	var document nsxDocument
	switch r.PathValue("category") {
	case "NSXVID":
		if match := nsxVID.FindStringSubmatch(file); match != nil {
			document = nsxDocument{Rev: "1", LTID: "1", Anno: "max-age=3600", Space: nsxSpace{ID: nsxID(match[2]), Multi: "r"}}
		}
	case "NSXWSV":
		if match := nsxWSV.FindStringSubmatch(file); match != nil {
			if match[2] == "WHATSNEW" {
				writeXML(w, r, whatsNewDocument(r.Context(), news))
				return
			}
			id := "psn-xmb-" + strings.ToLower(strings.ReplaceAll(match[2], "_", "-"))
			document = nsxDocument{Rev: "1", Anno: "max-age=3600", Space: nsxSpace{ID: id, Multi: "o"}}
		}
	}
	if document.Space.ID == "" {
		http.NotFound(w, r)
		return
	}
	writeXML(w, r, document)
}

func acknowledgeTelemetry(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func nsxID(kind string) string {
	switch kind {
	case "REGTOP":
		return "33025"
	case "GLOBAL":
		return "33027"
	case "LEGALTEXT":
		return "404"
	case "EMAILVERIFY":
		return "32769"
	case "PLUSICON":
		return "psn-plusicon"
	default:
		return "33030"
	}
}

func writeXML(w http.ResponseWriter, r *http.Request, document nsxDocument) {
	body, err := xml.Marshal(document)
	if err != nil {
		http.Error(w, "could not encode resource", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Cache-Control", document.Anno)
	w.Header().Set("Content-Length", strconv.Itoa(len(xml.Header)+len(body)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(append([]byte(xml.Header), body...))
	}
}
