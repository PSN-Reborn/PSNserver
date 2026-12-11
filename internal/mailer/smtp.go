package mailer

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

type SMTP struct {
	Address  string
	Username string
	Password string
	From     string
}

// Send uses implicit TLS and never falls back to a plaintext connection.
func (s SMTP) Send(ctx context.Context, address, subject, body string) error {
	return s.send(ctx, address, subject, body, &tls.Config{MinVersion: tls.VersionTLS12})
}

func (s SMTP) send(ctx context.Context, address, subject, body string, config *tls.Config) error {
	host, _, err := net.SplitHostPort(s.Address)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: config}
	conn, err := dialer.DialContext(ctx, "tcp", s.Address)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if s.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
			return err
		}
	}
	if err := client.Mail(s.From); err != nil {
		return err
	}
	if err := client.Rcpt(address); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	headers := []string{
		"From: " + (&mail.Address{Address: s.From}).String(),
		"To: " + (&mail.Address{Address: address}).String(),
		"Subject: " + subject,
		"Date: " + time.Now().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		body,
	}
	if _, err := io.WriteString(data, strings.Join(headers, "\r\n")); err != nil {
		return err
	}
	return data.Close()
}
