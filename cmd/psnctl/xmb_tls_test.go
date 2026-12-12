package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckXMBTLS(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()

	dir := t.TempDir()
	writeCA := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkXMBTLS(server.URL, dir); err == nil || !strings.Contains(err.Error(), "no firmware CA certificates") {
		t.Fatalf("expected missing firmware roots, got %v", err)
	}
	writeCA("CA_LIST.cer", append([]byte("# Firmware CA bundle\n"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})...))
	if err := checkXMBTLS(server.URL, dir); err != nil {
		t.Fatalf("trusted TLS endpoint: %v", err)
	}
	wrongName := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	var hostnameError x509.HostnameError
	if err := checkXMBTLS(wrongName, dir); !errors.As(err, &hostnameError) {
		t.Fatalf("expected hostname verification error, got %v", err)
	}
}
