package compat

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const xmbTTL = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<param><interval0>864000</interval0><interval1>864000</interval1><interval2>864000</interval2></param>"

var nsxVID = regexp.MustCompile(`^NSXVID-PN\.P3\.([A-Za-z]{2}|[0-9]{4})-(REGLINK|REGTOP|GLOBAL|LEGALTEXT|EMAILVERIFY|PLUSICON)[0-9]*(?:\.xml)?$`)
var nsxWSV = regexp.MustCompile(`^NSXWSV-PN\.P3\.([A-Za-z]{2})-(?:XMB_)?(TV_INSTALL|COLUMN_(?:MUSIC|VIDEO|TV|GAME|PSN|PHOTO|NETWORK|FRIEND|USERS|SETTINGS))[0-9]*(?:\.xml)?$`)

type nsxDocument struct { XMLName xml.Name `xml:"nsx"`; Rev string `xml:"rev,attr"`; LTID string `xml:"lt-id,attr,omitempty"`; Anno string `xml:"anno,attr"`; Space nsxSpace `xml:"spc"` }
type nsxSpace struct { ID string `xml:"id,attr"`; Multi string `xml:"multi,attr,omitempty"` }

func RegisterXMBResources(mux *http.ServeMux) {
	mux.HandleFunc("GET /np/resource/basic/ttl.xml", serveTTL)
	mux.HandleFunc("POST /basic_update/sec/update_mi", serveMediaInfo)
	mux.HandleFunc("GET /networktest/get_2m", serveTwoMB)
	mux.HandleFunc("POST /networktest/post", serveNetworkPost)
	mux.HandleFunc("POST /networktest/post_128", serveNetworkPost)
	mux.HandleFunc("GET /networktest/trial.txt", serveTrial)
	mux.HandleFunc("GET /update/ps3/list/{region}/ps3-updatelist.txt", serveUpdateList)
	mux.HandleFunc("GET /nsx/log", acknowledgeTelemetry)
	mux.HandleFunc("GET /nsx/sec/R9MD3C3K", acknowledgeTelemetry)
	mux.HandleFunc("/nsx/", serveNSX)
}

func serveTTL(w http.ResponseWriter, r *http.Request) { w.Header().Set("Content-Type", "text/xml; charset=utf-8"); w.Header().Set("Cache-Control", "max-age=3600"); w.Header().Set("Content-Length", strconv.Itoa(len(xmbTTL))); if r.Method != http.MethodHead { _, _ = io.WriteString(w, xmbTTL) } }
func serveMediaInfo(w http.ResponseWriter, r *http.Request) { var v struct { XMLName xml.Name `xml:"mediainfo"` }; d := xml.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)); if err := d.Decode(&v); err != nil || v.XMLName.Local != "mediainfo" { http.Error(w, "invalid update", 400); return }; w.Header().Set("Content-Type", "text/xml; charset=utf-8"); _, _ = io.WriteString(w, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<mediainfo result=\"00\"></mediainfo>") }
func serveTwoMB(w http.ResponseWriter, _ *http.Request) { const size = 2 << 20; w.Header().Set("Content-Type", "application/octet-stream"); w.Header().Set("Content-Length", strconv.Itoa(size)); b := make([]byte, 32<<10); for n := 0; n < size; n += len(b) { for i := range b { b[i] = byte((n+i)%251) }; _, _ = w.Write(b) } }
func serveNetworkPost(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, 16<<20)); w.Header().Set("Cache-Control", "no-store") }
func serveTrial(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "text/plain"); _, _ = io.WriteString(w, "OK\n") }
func serveUpdateList(w http.ResponseWriter, r *http.Request) { var b strings.Builder; b.WriteString("# PSN Reborn PS3 update list\n"); for d := 0; d < 256; d++ { fmt.Fprintf(&b, "Dest=%02x;ImageVersion=00000001;SystemSoftwareVersion=4.93;CDN=http://%s/update/ps3/image/;CDN_Timeout=30\n", d, r.Host) }; w.Header().Set("Content-Type", "text/plain"); w.Header().Set("Content-Length", strconv.Itoa(b.Len())); _, _ = io.WriteString(w, b.String()) }
func serveNSX(w http.ResponseWriter, r *http.Request) { p := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/"); if len(p) < 5 { http.NotFound(w, r); return }; f := p[len(p)-1]; if m := nsxVID.FindStringSubmatch(f); m != nil { writeXML(w, nsxDocument{Rev: "1", LTID: "1", Anno: "max-age=3600", Space: nsxSpace{nsxID(m[2]), "r"}}); return }; if m := nsxWSV.FindStringSubmatch(f); m != nil { writeXML(w, nsxDocument{Rev: "1", Anno: "max-age=3600", Space: nsxSpace{"psn-xmb-" + strings.ToLower(strings.ReplaceAll(m[2], "_", "-")), "o"}}); return }; http.NotFound(w, r) }
func acknowledgeTelemetry(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Cache-Control", "no-store"); w.WriteHeader(http.StatusOK) }
func nsxID(k string) string { switch k { case "REGTOP": return "33025"; case "GLOBAL": return "33027"; case "LEGALTEXT": return "404"; case "EMAILVERIFY": return "32769"; case "PLUSICON": return "psn-plusicon"; default: return "33030" } }
func writeXML(w http.ResponseWriter, v any) { b, err := xml.Marshal(v); if err != nil { http.Error(w, "marshal failed", 500); return }; b = append([]byte(xml.Header), b...); w.Header().Set("Content-Type", "text/xml; charset=utf-8"); w.Header().Set("Cache-Control", "max-age=3600"); w.Header().Set("Content-Length", strconv.Itoa(len(b))); _, _ = w.Write(b) }
