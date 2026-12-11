package compat

import (
	"encoding/binary"
	"net/http"
	"strconv"
)

var nativeCountries = makeCountryReply()

func serveCountries(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("service") {
	case "reg", "cam", "store", "upgrade", "pwd":
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(nativeCountries)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(nativeCountries)
}

func makeCountryReply() []byte {
	// Advertise only the English locales backed by the current account setup.
	var entries []byte
	for _, country := range []struct {
		code   string
		region uint32
		name   string
	}{
		{"us", 1, "United States"},
		{"gb", 2, "United Kingdom"},
	} {
		value := make([]byte, 11)
		copy(value, country.code)
		binary.BigEndian.PutUint32(value[3:], country.region)

		language := [8]byte{'e', 'n'}
		name := [71]byte{'e', 'n'}
		copy(name[6:], country.name)
		value = appendNativeList(value, 0x5c, 1, appendNativeElement(nil, 0x5c, language[:]))
		value = appendNativeList(value, 0x9b, 1, appendNativeElement(nil, 0x9b, name[:]))
		entries = appendNativeElement(entries, 0x5b, value)
	}
	return appendNativeList(make([]byte, 4), 0x5b, 2, entries)
}

func appendNativeElement(dst []byte, tag uint16, value []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, tag)
	dst = binary.BigEndian.AppendUint16(dst, uint16(len(value)))
	return append(dst, value...)
}

func appendNativeList(dst []byte, tag, count uint16, entries []byte) []byte {
	value := binary.BigEndian.AppendUint16(nil, tag)
	value = binary.BigEndian.AppendUint16(value, count)
	return appendNativeElement(dst, 1, append(value, entries...))
}
