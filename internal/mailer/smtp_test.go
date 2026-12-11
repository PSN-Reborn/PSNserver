package mailer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestSMTPImplicitTLS(t *testing.T) {
	fixture := httptest.NewTLSServer(nil)
	fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	listener, err := tls.Listen("tcp", "127.0.0.1:0", fixture.TLS)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	result := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			result <- err
			return
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			result <- err
			return
		}
		result <- acceptMail(textproto.NewConn(conn))
	}()
	smtp := SMTP{Address: listener.Addr().String(), From: "psn@example.test"}
	if err := smtp.send(context.Background(), "user@example.test", "Verify email", "One-time token: sample", &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func acceptMail(conn *textproto.Conn) error {
	steps := []struct {
		reply string
		want  string
	}{
		{"220 localhost ESMTP", "EHLO localhost"},
		{"250 localhost", "MAIL FROM:<psn@example.test>"},
		{"250 sender accepted", "RCPT TO:<user@example.test>"},
		{"250 recipient accepted", "DATA"},
	}
	for _, step := range steps {
		if err := conn.PrintfLine("%s", step.reply); err != nil {
			return err
		}
		line, err := conn.ReadLine()
		if err != nil {
			return err
		}
		if line != step.want {
			return fmt.Errorf("SMTP command %q, want %q", line, step.want)
		}
	}
	if err := conn.PrintfLine("354 send message"); err != nil {
		return err
	}
	data, err := conn.ReadDotBytes()
	if err != nil {
		return err
	}
	if !strings.Contains(string(data), "Subject: Verify email\n") || !strings.HasSuffix(string(data), "\n\nOne-time token: sample\n") {
		return fmt.Errorf("unexpected SMTP content: %q", data)
	}
	return conn.PrintfLine("250 message accepted")
}
