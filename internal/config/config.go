package config

import (
	"encoding/hex"
	"errors"
	"net"
	"net/mail"
	"net/url"
	"os"
	"time"
)

type Config struct {
	ListenAddr            string
	DatabaseURL           string
	LogLevel              string
	SessionTTL            time.Duration
	DeviceVerificationURI string
	SMTPAddress           string
	SMTPUsername          string
	SMTPPassword          string
	SMTPFrom              string
	NativeTicketKeyPath   string
	TLSCertPath           string
	TLSKeyPath            string
	NativeXMPPAddr        string
	BasicResourceKey      []byte
	TrophyResourceKey     []byte
	MatchingResourceKey   []byte
}

func Load() (Config, error) {
	c := Config{
		ListenAddr:            envOr("PSN_LISTEN_ADDR", "127.0.0.1:8080"),
		DatabaseURL:           os.Getenv("PSN_DATABASE_URL"),
		LogLevel:              envOr("PSN_LOG_LEVEL", "info"),
		SessionTTL:            15 * time.Minute,
		DeviceVerificationURI: os.Getenv("PSN_DEVICE_VERIFICATION_URI"),
		SMTPAddress:           os.Getenv("PSN_SMTP_ADDRESS"), SMTPUsername: os.Getenv("PSN_SMTP_USERNAME"),
		SMTPPassword: os.Getenv("PSN_SMTP_PASSWORD"), SMTPFrom: os.Getenv("PSN_SMTP_FROM"),
		NativeTicketKeyPath: os.Getenv("PSN_NATIVE_TICKET_KEY"),
		TLSCertPath:         os.Getenv("PSN_TLS_CERT"),
		TLSKeyPath:          os.Getenv("PSN_TLS_KEY"),
		NativeXMPPAddr:      os.Getenv("PSN_NATIVE_XMPP_ADDR"),
	}
	for name, key := range map[string]*[]byte{
		"PSN_BASIC_RESOURCE_KEY": &c.BasicResourceKey, "PSN_TROPHY_RESOURCE_KEY": &c.TrophyResourceKey,
		"PSN_MATCHING_RESOURCE_KEY": &c.MatchingResourceKey,
	} {
		if value := os.Getenv(name); value != "" {
			decoded, err := hex.DecodeString(value)
			if err != nil || len(decoded) != 20 {
				return Config{}, errors.New(name + " must contain 40 hex digits")
			}
			*key = decoded
		}
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("PSN_DATABASE_URL is required")
	}
	if (c.TLSCertPath == "") != (c.TLSKeyPath == "") {
		return Config{}, errors.New("PSN_TLS_CERT and PSN_TLS_KEY must be configured together")
	}
	if c.NativeTicketKeyPath != "" && c.TLSCertPath == "" {
		return Config{}, errors.New("native account routes require PSN_TLS_CERT and PSN_TLS_KEY")
	}
	if c.NativeXMPPAddr != "" && c.NativeTicketKeyPath == "" {
		return Config{}, errors.New("PSN_NATIVE_XMPP_ADDR requires PSN_NATIVE_TICKET_KEY")
	}
	if c.SMTPAddress != "" {
		host, port, err := net.SplitHostPort(c.SMTPAddress)
		from, fromErr := mail.ParseAddress(c.SMTPFrom)
		if err != nil || host == "" || port == "" || fromErr != nil || from.Address != c.SMTPFrom || (c.SMTPUsername == "") != (c.SMTPPassword == "") {
			return Config{}, errors.New("invalid SMTP address, sender, or credentials")
		}
	} else if c.SMTPFrom != "" || c.SMTPUsername != "" || c.SMTPPassword != "" {
		return Config{}, errors.New("PSN_SMTP_ADDRESS is required for SMTP delivery")
	}
	if c.DeviceVerificationURI != "" {
		u, err := url.Parse(c.DeviceVerificationURI)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
			(u.Scheme != "https" && (u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1"))) {
			return Config{}, errors.New("PSN_DEVICE_VERIFICATION_URI must be an HTTPS or loopback HTTP URL")
		}
	}
	if value := os.Getenv("PSN_SESSION_TTL"); value != "" {
		duration, err := time.ParseDuration(value)
		if err != nil || duration < time.Minute || duration > time.Hour {
			return Config{}, errors.New("PSN_SESSION_TTL must be between 1m and 1h")
		}
		c.SessionTTL = duration
	}
	return c, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
