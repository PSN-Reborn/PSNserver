package compat

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"net/http"
	"net/url"
	"strings"
	"time"
)

//go:embed whatsnew/*.jpg whatsnew/*.png
var whatsNewImages embed.FS

const whatsNewOrigin = "https://psn.lcereborn.xyz"

func serveGuestSession(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}
	country, language := nativeGuestLocale(r.PostForm)
	if (country != "us" && country != "gb") || language != "en" {
		writeNativeReply(w, []byte{0, 0x46, 0, 0})
		return
	}

	// RegCam 4.93 dispatches operation 0x42 to the locale and session parser
	// at 0xDC128/0xDD9AC. The guest token has no account or ticket authority.
	guest := make([]byte, 0x38)
	copy(guest[25:28], country)
	copy(guest[28:34], language)
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		http.Error(w, "guest session unavailable", http.StatusServiceUnavailable)
		return
	}
	guest = appendNativeElement(guest, 0x5d, token[:])
	reply := appendNativeElement(make([]byte, 4), 0x5e, guest)
	writeNativeReply(w, appendNativeList(reply, 0x16, 0, nil))
}

func serveGuestLogout(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		http.Error(w, "HTTPS required", http.StatusForbidden)
		return
	}
	// RegCam closes the store session after the locale exchange. Guest tokens
	// are stateless and do not grant access to any authenticated route.
	writeNativeReply(w, make([]byte, 4))
}

func nativeGuestLocale(form url.Values) (country, language string) {
	if form.Has("country") || form.Has("language") {
		if len(form["country"]) == 1 && len(form["language"]) == 1 {
			return strings.ToLower(form.Get("country")), strings.ToLower(form.Get("language"))
		}
		return "", ""
	}

	// RegCam can send fields under a common period-delimited prefix.
	found := false
	for key, values := range form {
		prefix, ok := strings.CutSuffix(key, ".country")
		if !ok || !form.Has(prefix+".language") {
			continue
		}
		languages := form[prefix+".language"]
		if found || len(values) != 1 || len(languages) != 1 {
			return "", ""
		}
		found = true
		country, language = strings.ToLower(values[0]), strings.ToLower(languages[0])
	}
	return country, language
}

type nsxMaterial struct {
	ID       string     `xml:"id,attr"`
	Name     string     `xml:"mname,attr"`
	From     string     `xml:"from,attr"`
	Until    string     `xml:"until,attr"`
	LastMod  string     `xml:"lastm,attr"`
	Anno     string     `xml:"anno,attr"`
	Image    nsxLink    `xml:"url"`
	Target   nsxLink    `xml:"target"`
	Country  nsxCountry `xml:"cntry"`
	Language string     `xml:"lang"`
}

type nsxLink struct {
	Type string `xml:"type,attr"`
	URL  string `xml:",chardata"`
}

type nsxCountry struct {
	AgeLimit int    `xml:"agelmt,attr"`
	Code     string `xml:",chardata"`
}

type WhatsNewTile struct {
	ID          string
	Title       string
	PublishedAt time.Time
	UpdatedAt   time.Time
}

type WhatsNewSource func(context.Context) ([]WhatsNewTile, error)

func whatsNewDocument(ctx context.Context, news WhatsNewSource) nsxDocument {
	document := nsxDocument{Version: "1.0", Rev: "4", LTID: "131", Anno: "max-age=300",
		Space: nsxSpace{ID: "33537", Repeat: "t", Multi: "o", Anno: "csxad=0"}}
	if news != nil {
		if tiles, err := news(ctx); err == nil {
			const date = "2006-01-02T15:04:05.000Z"
			for _, tile := range tiles {
				url := whatsNewOrigin + "/nsx/whatsnew/news/" + tile.ID
				document.Space.Materials = append(document.Space.Materials, nsxMaterial{
					ID: tile.ID, Name: tile.Title, From: tile.PublishedAt.UTC().Format(date), Until: "2100-12-31T23:59:00.000Z",
					LastMod: tile.UpdatedAt.UTC().Format(date), Anno: "picks=1",
					Image:  nsxLink{Type: "2", URL: url + "/" + tile.UpdatedAt.UTC().Format("20060102T150405.000000Z") + "/tile.png"},
					Target: nsxLink{Type: "u", URL: url}, Country: nsxCountry{Code: "all"}, Language: "all",
				})
			}
		}
	}
	for _, tile := range []struct{ id, title, image, target string }{
		{"1900000001", "Minecraft: PlayStation 3 Edition", "minecraft.png", "/nsx/whatsnew/minecraft"},
		{"1900000003", "Grand Theft Auto V", "gta-v.png", "/nsx/whatsnew/gta-v"},
	} {
		document.Space.Materials = append(document.Space.Materials, nsxMaterial{
			ID: tile.id, Name: tile.title, From: "2020-01-01T00:00:00.000Z", Until: "2100-12-31T23:59:00.000Z",
			LastMod: "2026-12-13T00:00:00.000Z", Anno: "picks=1",
			Image:  nsxLink{Type: "2", URL: whatsNewOrigin + "/nsx/whatsnew/" + tile.image},
			Target: nsxLink{Type: "u", URL: whatsNewOrigin + tile.target},
			// Explore 4.93 accepts "all" for both filters. These community tiles
			// are available regardless of console locale or sign-in state.
			Country: nsxCountry{Code: "all"}, Language: "all",
		})
	}
	return document
}

func registerWhatsNew(mux *http.ServeMux) {
	mux.HandleFunc("GET /nsx/whatsnew/{item}", func(w http.ResponseWriter, r *http.Request) {
		item := r.PathValue("item")
		switch item {
		case "minecraft.png", "gta-v.png", "minecraft.jpg", "minecraft-icon.jpg", "gta-v.jpg", "psn-reborn.jpg":
			if item == "minecraft.jpg" {
				item = "minecraft-icon.jpg"
			}
			image, err := whatsNewImages.ReadFile("whatsnew/" + item)
			if err != nil {
				http.Error(w, "tile image unavailable", http.StatusInternalServerError)
				return
			}
			if strings.HasSuffix(item, ".png") {
				w.Header().Set("Content-Type", "image/png")
			} else {
				w.Header().Set("Content-Type", "image/jpeg")
			}
			w.Header().Set("Cache-Control", "public, max-age=3600")
			http.ServeContent(w, r, item, time.Time{}, bytes.NewReader(image))
		case "minecraft", "gta-v", "about":
			page := `<h1>PSN Reborn</h1><p>Community network service for PlayStation 3.</p>`
			switch item {
			case "minecraft":
				page = `<h1>Minecraft: PlayStation 3 Edition</h1><p>Find your installed copy under Game in the XMB. This tile opens game information.</p>`
			case "gta-v":
				page = `<h1>Grand Theft Auto V</h1><p>Find your installed copy under Game in the XMB. This tile opens game information.</p>`
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.Method != http.MethodHead {
				_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8">` + page))
			}
		default:
			http.NotFound(w, r)
		}
	})
}
