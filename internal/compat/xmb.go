package compat

import (
	"encoding/xml"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// XMBHandler serves documented firmware resource endpoints. Native account
// tickets remain separate until their signing and trust configuration exists.
type XMBHandler struct{}

var nsxVID = regexp.MustCompile(`^NSXVID-PN\.P3\.([A-Za-z]{2}|[0-9]{4})-(REGLINK|REGTOP|GLOBAL|LEGALTEXT|EMAILVERIFY|PLUSICON)[0-9]*(?:\.xml)?$`)
var nsxWSV = regexp.MustCompile(`^NSXWSV-PN\.P3\.([A-Za-z]{2})-(?:XMB_)?(TV_INSTALL|COLUMN_(?:MUSIC|VIDEO|TV|GAME|PSN|PHOTO|NETWORK|FRIEND|USERS|SETTINGS))[0-9]*(?:\.xml)?$`)

type nsx struct { XMLName xml.Name `xml:"nsx"`; Rev string `xml:"rev,attr"`; LTID string `xml:"lt-id,attr,omitempty"`; Anno string `xml:"anno,attr"`; Space space `xml:"spc"` }
type space struct { ID string `xml:"id,attr"`; Multi string `xml:"multi,attr,omitempty"` }

func (XMBHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/np/resource/basic/ttl.xml" { if !readOnly(w, r) { return }; writeXML(w, r, struct { XMLName xml.Name `xml:"param"`; A int `xml:"interval0"`; B int `xml:"interval1"`; C int `xml:"interval2"` }{864000, 864000, 864000}); return }
	if r.URL.Path == "/nsx/log" || r.URL.Path == "/nsx/sec/R9MD3C3K" { if !readOnly(w, r) { return }; w.Header().Set("Cache-Control", "no-store"); w.WriteHeader(http.StatusOK); return }
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) < 5 || parts[0] != "nsx" || !readOnly(w, r) { if len(parts) >= 5 && parts[0] == "nsx" { http.Error(w, "method not allowed", http.StatusMethodNotAllowed) } else { http.NotFound(w, r) }; return }
	file := parts[len(parts)-1]
	if m := nsxVID.FindStringSubmatch(file); m != nil { writeXML(w, r, nsx{Rev: "1", LTID: "1", Anno: "max-age=3600", Space: space{ID: nsxID(m[2]), Multi: "r"}}); return }
	if m := nsxWSV.FindStringSubmatch(file); m != nil { writeXML(w, r, nsx{Rev: "1", Anno: "max-age=3600", Space: space{ID: "psn-xmb-" + strings.ToLower(strings.ReplaceAll(m[2], "_", "-")), Multi: "o"}}); return }
	http.NotFound(w, r)
}

func readOnly(w http.ResponseWriter, r *http.Request) bool { if r.Method == http.MethodGet || r.Method == http.MethodHead { return true }; w.Header().Set("Allow", "GET, HEAD"); return false }
func nsxID(kind string) string { switch kind { case "REGTOP": return "33025"; case "GLOBAL": return "33027"; case "LEGALTEXT": return "404"; case "EMAILVERIFY": return "32769"; case "PLUSICON": return "psn-plusicon"; default: return "33030" } }
func writeXML(w http.ResponseWriter, r *http.Request, value any) { b, err := xml.Marshal(value); if err != nil { http.Error(w, "marshal failed", 500); return }; body := append([]byte(xml.Header), b...); w.Header().Set("Content-Type", "text/xml; charset=utf-8"); w.Header().Set("Content-Length", strconv.Itoa(len(body))); w.Header().Set("Cache-Control", "max-age=3600"); if r.Method != http.MethodHead { _, _ = w.Write(body) } }
