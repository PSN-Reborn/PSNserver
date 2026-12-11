package compat

import (
	"crypto/rand"
	"encoding/xml"
	"encoding/binary"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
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

// SCEI-0 is PS3 clock synchronization. It carries server time in firmware's
// ticket envelope and has no account identity or project signing extension.
func serveClockAuth(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.PostForm.Get("type") != "0" || r.PostForm.Get("serviceid") != "SCEI-0" {
		navError(w, 1)
		return
	}
	ticket, err := clockTicket(time.Now().UTC())
	if err != nil {
		http.Error(w, "clock ticket generation failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/x-i-5-ticket")
	w.Header().Set("X-I-5-Status", "OK")
	w.Header().Set("X-I-5-Version", "4.0")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(ticket)))
	_, _ = w.Write(ticket)
}

func navError(w http.ResponseWriter, reason byte) {
	w.Header().Set("Content-Type", "application/x-i-5-ticket")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-I-5-Status", "NG; reason="+strconv.FormatInt(int64(reason), 16))
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusOK)
}

func clockTicket(now time.Time) ([]byte, error) {
	nonce := make([]byte, 20)
	if _, err := rand.Read(nonce); err != nil { return nil, err }
	region := []byte{'u', 's', 0, 1}
	values := [][]byte{nonce, make([]byte, 4), u64(now.UnixMilli()), u64(now.Add(time.Hour).UnixMilli()), make([]byte, 8), make([]byte, 32), region, []byte{'u', 'n', 0, 0}, fixed("SCEI-0", 24), make([]byte, 4), make([]byte, 4), make([]byte, 8)}
	tags := []uint16{8, 1, 7, 7, 2, 4, 8, 4, 8, 0x3011, 1, 7}
	var body []byte
	for i, value := range values { body = append(body, nativeElement(tags[i], value)...)}
	ticket := append([]byte{0x40, 0, 0, 0}, nativeWideElement(0x3000, body)...)
	ticket = append(ticket, nativeWideElement(0x3010, nil)...)
	ticket = append(ticket, nativeElement(8, make([]byte, 8))...)
	ticket = append(ticket, nativeElement(8, make([]byte, 64))...)
	return ticket, nil
}

func fixed(value string, size int) []byte { b := make([]byte, size); copy(b, value); return b }
func u64(value int64) []byte { b := make([]byte, 8); binary.BigEndian.PutUint64(b, uint64(value)); return b }
func nativeElement(tag uint16, value []byte) []byte { b := make([]byte, 4); binary.BigEndian.PutUint16(b, tag); binary.BigEndian.PutUint16(b[2:], uint16(len(value))); return append(b, value...) }
func nativeWideElement(tag uint16, value []byte) []byte { b := make([]byte, 6); binary.BigEndian.PutUint16(b, tag); binary.BigEndian.PutUint32(b[2:], uint32(len(value))); return append(b, value...) }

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
