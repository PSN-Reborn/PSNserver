package config

import (
	"encoding/hex"
	"errors"
	"net"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ListenAddr                  string
	DatabaseURL                 string
	LogLevel                    string
	SessionTTL                  time.Duration
	DeviceVerificationURI       string
	SMTPAddress                 string
	SMTPUsername                string
	SMTPPassword                string
	SMTPFrom                    string
	NativeTicketKeyPath         string
	TLSCertPath                 string
	TLSKeyPath                  string
	NativeXMPPAddr              string
	NativeProfileHost           string
	NativeAvatarPath            string
	BasicResourceKey            []byte
	TrophyResourceKey           []byte
	TrophyServiceHost           string
	MatchingResourceKey         []byte
	MatchingAgentHost           string
	MatchingAgentPort           uint16
	RankingResourceKey          []byte
	RankingServiceHost          string
	GameAccountSocket           string
	ReportResourceKey           []byte
	MatchingTitles              []string
	RankingTitles               []string
	AdminRankingURL             string
	AdminMatchingProbeAddr      string
	AdminScoreDatabaseURL       string
	AdminMatchmakingDatabaseURL string
	GameRegistryPath            string
	GameRegistryGenerations     string
	GameRegistryHelper          string
	StorePackageDir             string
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
		NativeTicketKeyPath:         os.Getenv("PSN_NATIVE_TICKET_KEY"),
		TLSCertPath:                 os.Getenv("PSN_TLS_CERT"),
		TLSKeyPath:                  os.Getenv("PSN_TLS_KEY"),
		NativeXMPPAddr:              os.Getenv("PSN_NATIVE_XMPP_ADDR"),
		NativeProfileHost:           envOr("PSN_NATIVE_PROFILE_HOST", "psn.lcereborn.xyz"),
		NativeAvatarPath:            os.Getenv("PSN_NATIVE_AVATAR_PATH"),
		TrophyServiceHost:           os.Getenv("PSN_TROPHY_SERVICE_HOST"),
		RankingServiceHost:          os.Getenv("PSN_RANKING_SERVICE_HOST"),
		GameAccountSocket:           os.Getenv("PSN_GAME_ACCOUNT_SOCKET"),
		AdminRankingURL:             os.Getenv("PSN_ADMIN_RANKING_URL"),
		AdminMatchingProbeAddr:      os.Getenv("PSN_ADMIN_MATCHING_PROBE_ADDR"),
		AdminScoreDatabaseURL:       os.Getenv("PSN_ADMIN_SCORE_DATABASE_URL"),
		AdminMatchmakingDatabaseURL: os.Getenv("PSN_ADMIN_MATCHMAKING_DATABASE_URL"),
		StorePackageDir:             os.Getenv("PSN_STORE_PACKAGE_DIR"),
	}
	for name, target := range map[string]*[]string{
		"PSN_MATCHING_DISCOVERY_TITLES": &c.MatchingTitles,
		"PSN_RANKING_DISCOVERY_TITLES":  &c.RankingTitles,
	} {
		titles, err := parseServiceTitles(envOr(name, "NPWR05636_00"))
		if err != nil {
			return Config{}, errors.New(name + ": " + err.Error())
		}
		*target = titles
	}
	if net.ParseIP(c.NativeProfileHost) != nil || !validDNSName(c.NativeProfileHost) {
		return Config{}, errors.New("PSN_NATIVE_PROFILE_HOST must be a DNS hostname")
	}
	if c.AdminRankingURL != "" {
		u, err := url.Parse(c.AdminRankingURL)
		if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
			return Config{}, errors.New("PSN_ADMIN_RANKING_URL must be a loopback HTTP origin")
		}
		c.AdminRankingURL = strings.TrimRight(c.AdminRankingURL, "/")
	}
	if path := os.Getenv("PSN_GAME_REGISTRY"); path != "" {
		c.GameRegistryPath = path
		if os.Getenv("PSN_MATCHING_DISCOVERY_TITLES") != "" || os.Getenv("PSN_RANKING_DISCOVERY_TITLES") != "" {
			return Config{}, errors.New("PSN_GAME_REGISTRY cannot be combined with discovery title overrides")
		}
		registry, err := LoadGameRegistry(path)
		if err != nil {
			return Config{}, err
		}
		c.MatchingTitles, c.RankingTitles = registry.DiscoveryTitles()
	}
	c.GameRegistryGenerations = os.Getenv("PSN_GAME_REGISTRY_GENERATIONS")
	c.GameRegistryHelper = os.Getenv("PSN_GAME_REGISTRY_HELPER")
	if (c.GameRegistryGenerations != "" || c.GameRegistryHelper != "") && (c.GameRegistryPath == "" || c.GameRegistryGenerations == "" || c.GameRegistryHelper == "") {
		return Config{}, errors.New("registry editing requires registry path, generations directory and helper")
	}
	if c.TrophyServiceHost != "" && (net.ParseIP(c.TrophyServiceHost) != nil || !validDNSName(c.TrophyServiceHost)) {
		return Config{}, errors.New("PSN_TROPHY_SERVICE_HOST must be a DNS hostname")
	}
	for name, key := range map[string]*[]byte{
		"PSN_BASIC_RESOURCE_KEY": &c.BasicResourceKey, "PSN_TROPHY_RESOURCE_KEY": &c.TrophyResourceKey,
		"PSN_MATCHING_RESOURCE_KEY": &c.MatchingResourceKey,
		"PSN_RANKING_RESOURCE_KEY":  &c.RankingResourceKey,
		"PSN_REPORT_RESOURCE_KEY":   &c.ReportResourceKey,
	} {
		if value := os.Getenv(name); value != "" {
			decoded, err := hex.DecodeString(value)
			if err != nil || len(decoded) != 20 {
				return Config{}, errors.New(name + " must contain 40 hex digits")
			}
			*key = decoded
		}
	}
	if addr := os.Getenv("PSN_MATCHING_AGENT_ADDR"); addr != "" {
		host, port, err := net.SplitHostPort(addr)
		number, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || !validDNSName(host) || net.ParseIP(host) != nil || portErr != nil || number == 0 {
			return Config{}, errors.New("PSN_MATCHING_AGENT_ADDR must contain a DNS hostname and a port")
		}
		if len(c.MatchingResourceKey) == 0 {
			return Config{}, errors.New("PSN_MATCHING_AGENT_ADDR requires PSN_MATCHING_RESOURCE_KEY")
		}
		c.MatchingAgentHost, c.MatchingAgentPort = host, uint16(number)
	}
	if host := c.RankingServiceHost; host != "" {
		if !validDNSName(host) || net.ParseIP(host) != nil {
			return Config{}, errors.New("PSN_RANKING_SERVICE_HOST must be a DNS hostname")
		}
		if len(c.RankingResourceKey) == 0 {
			return Config{}, errors.New("PSN_RANKING_SERVICE_HOST requires PSN_RANKING_RESOURCE_KEY")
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
	if c.GameAccountSocket != "" && (c.NativeTicketKeyPath == "" || !strings.HasPrefix(c.GameAccountSocket, "/")) {
		return Config{}, errors.New("PSN_GAME_ACCOUNT_SOCKET requires an absolute Unix socket path and PSN_NATIVE_TICKET_KEY")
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

// Discovery lists only titles provisioned in the corresponding shared backend.
func parseServiceTitles(value string) ([]string, error) {
	pattern := regexp.MustCompile(`^NPWR[0-9]{5}_[0-9]{2}$`)
	var titles []string
	seen := make(map[string]bool)
	for _, entry := range strings.Split(value, ",") {
		title := strings.TrimSpace(entry)
		if !pattern.MatchString(title) {
			return nil, errors.New("expected comma-separated NP communication IDs")
		}
		if !seen[title] {
			titles = append(titles, title)
			seen[title] = true
		}
	}
	return titles, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func validDNSName(name string) bool {
	if len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
