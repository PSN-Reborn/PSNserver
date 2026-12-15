package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"io"
	"net"
	"os"
	"time"
)

func probeXMPP(ctx context.Context, address, hostname, certPath string) string {
	if address == "" || hostname == "" {
		return "not_configured"
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	if certPath != "" {
		pem, err := os.ReadFile(certPath)
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return "trust_configuration_error"
		}
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 2 * time.Second}, Config: &tls.Config{ServerName: hostname, RootCAs: roots, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return "tls_or_connection_failed"
	}
	defer conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	conn.SetDeadline(deadline)
	if _, err = io.WriteString(conn, `<stream:stream xmlns="jabber:client" xmlns:stream="http://etherx.jabber.org/streams" version="1.0">`); err != nil {
		return "stream_write_failed"
	}
	return readXMPPFeatures(io.LimitReader(conn, 16384))
}

func readXMPPFeatures(reader io.Reader) string {
	decoder := xml.NewDecoder(reader)
	depth, featureDepth := 0, 0
	found := false
	for {
		token, err := decoder.Token()
		if err != nil {
			return "invalid_or_incomplete_features"
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 && (value.Name.Space != "http://etherx.jabber.org/streams" || value.Name.Local != "stream") {
				return "unexpected_stream"
			}
			if depth == 2 && value.Name.Space == "http://etherx.jabber.org/streams" && value.Name.Local == "features" {
				featureDepth = depth
			}
			if featureDepth > 0 && value.Name.Space == "urn:ietf:params:xml:ns:xmpp-sasl" && value.Name.Local == "mechanism" {
				var mechanism string
				if decoder.DecodeElement(&mechanism, &value) != nil {
					return "invalid_or_incomplete_features"
				}
				depth--
				found = found || mechanism == "I5R-TICKET-AUTH"
			}
		case xml.EndElement:
			if featureDepth > 0 && depth == featureDepth {
				if found {
					return "stream_features_verified_auth_not_tested"
				}
				return "ticket_auth_not_advertised"
			}
			depth--
		}
	}
}
