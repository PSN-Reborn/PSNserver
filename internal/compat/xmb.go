package compat

import (
	"encoding/xml"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const xmbTTL = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<param><interval0>864000</interval0><interval1>864000</interval1><interval2>864000</interval2></param>"

var nsxVID = regexp.MustCompile(`^NSXVID-PN\.P3\.([A-Za-z]{2}|[0-9]{4})-(REGLINK|REGTOP|GLOBAL|LEGALTEXT|EMAILVERIFY|PLUSICON)[0-9]*(?:\.xml)?$`)
var nsxWSV = regexp.MustCompile(`^NSXWSV-PN\.P3\.([A-Za-z]{2})-(?:XMB_)?(TV_INSTALL|COLUMN_(?:MUSIC|VIDEO|TV|GAME|PSN|PHOTO|NETWORK|FRIEND|USERS|SETTINGS))[0-9]*(?:\.xml)?$`)
var nsxKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type nsxDocument struct {
	XMLName xml.Name `xml:"nsx"`
	Rev     string   `xml:"rev,attr"`
	LTID    string   `xml:"lt-id,attr,omitempty"`
	Anno    string   `xml:"anno,attr"`
	Space   nsxSpace `xml:"spc"`
}

type nsxSpace struct {
	ID    string `xml:"id,attr"`
	Multi string `xml:"multi,attr,omitempty"`
}

func RegisterXMBResources(mux *http.ServeMux) {
	mux.HandleFunc("GET /np/resource/basic/ttl.xml", serveTTL)
	mux.HandleFunc("GET /networktest/get_2m", serveTwoMB)
	mux.HandleFunc("POST /networktest/post", serveNetworkPost)
	mux.HandleFunc("POST /networktest/post_128", serveNetworkPost)
	mux.HandleFunc("GET /networktest/trial.txt", serveTrial)
	mux.HandleFunc("GET /nsx/log", acknowledgeTelemetry)
	mux.HandleFunc("GET /nsx/sec/R9MD3C3K", acknowledgeTelemetry)
	mux.HandleFunc("GET /nsx/view/c/{category}/{file}", serveNSX)
	mux.HandleFunc("GET /nsx/view/{key}/c/{category}/{file}", serveNSX)
	mux.HandleFunc("GET /nsx/sec/{key}/c/{category}/{file}", serveNSX)
	mux.HandleFunc("POST /native/{service}/getCountries.action", serveCountries)
	mux.HandleFunc("POST /nav/auth", serveClockAuth)
}

func serveTTL(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(xmbTTL)))
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, xmbTTL)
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

func serveNSX(w http.ResponseWriter, r *http.Request) {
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
