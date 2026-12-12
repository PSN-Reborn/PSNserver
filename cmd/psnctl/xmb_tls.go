package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func checkXMBTLS(origin, certDir string) error {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("expected an HTTPS origin, such as https://psn.lcereborn.xyz")
	}
	roots, err := firmwareRoots(certDir)
	if err != nil {
		return err
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", addr, &tls.Config{
		ServerName: u.Hostname(),
		RootCAs:    roots,
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS12,
	})
	if err != nil {
		return fmt.Errorf("XMB TLS preflight for %s using firmware CA certificates: %w", addr, err)
	}
	return conn.Close()
}

func firmwareRoots(dir string) (*x509.CertPool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read firmware CA directory: %w", err)
	}
	roots := x509.NewCertPool()
	count := 0
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if entry.IsDir() || !strings.HasSuffix(name, ".cer") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read firmware CA: %w", err)
		}
		if roots.AppendCertsFromPEM(data) {
			count++
			continue
		}
		cert, err := x509.ParseCertificate(data)
		if err != nil {
			return nil, fmt.Errorf("parse firmware CA %s: %w", entry.Name(), err)
		}
		roots.AddCert(cert)
		count++
	}
	if count == 0 {
		return nil, fmt.Errorf("no firmware CA certificates found in %s", dir)
	}
	return roots, nil
}
