package config

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	CollabURL           string
	CollabSecret        string
	CollabInternalAddr  string
	DatabaseURL         string
	Env                 string
	Host                string
	Port                int
	JWTSecret           []byte
	AppURL              url.URL
	AllowedOrigins      []string
	DevVerificationCode string
	AllowSignup         bool
	// DisableEmailCodeLogin turns off signing in with an emailed code
	// (BATON_EMAIL_CODE_LOGIN=false); only GitHub or OIDC signs in then.
	DisableEmailCodeLogin   bool
	AllowedEmails           []string
	AllowedEmailDomains     []string
	AuthTokenTTL            time.Duration
	StorageDir              string
	CLIDistDir              string
	MaxUploadMB             int
	SMTPHost                string
	SMTPPort                int
	SMTPUser                string
	SMTPPass                string
	SMTPFrom                string
	ResendAPIKey            string
	ResendAPIURL            string
	GitHubClientID          string
	GitHubClientSecret      string
	GitHubBaseURL           string
	GitHubAPIURL            string
	OIDCIssuerURL           string
	OIDCClientID            string
	OIDCClientSecret        string
	OIDCDisplayName         string
	AllowPrivateWebhookURLs bool
	WeixinILinkBaseURL      string
	AssistLLMBaseURL        string
	AssistLLMModel          string
	AssistLLMAPIKey         string
}

// GitHubConfigured reports whether GitHub sign-in has a complete client.
func (c Config) GitHubConfigured() bool {
	return strings.TrimSpace(c.GitHubClientID) != "" && strings.TrimSpace(c.GitHubClientSecret) != ""
}

// OIDCConfigured reports whether OIDC sign-in has an issuer and a complete client.
func (c Config) OIDCConfigured() bool {
	return strings.TrimSpace(c.OIDCIssuerURL) != "" && strings.TrimSpace(c.OIDCClientID) != "" &&
		strings.TrimSpace(c.OIDCClientSecret) != ""
}

var verificationCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

// Browsers treat a host ending in a decimal or hexadecimal label as IPv4.
var ipv4HostSuffix = regexp.MustCompile(`(?i)(^|\.)([0-9]+|0x[0-9a-f]*)\.?$`)

func Load() (Config, error) {
	cfg := Config{
		CollabURL: os.Getenv("BATON_COLLAB_URL"), CollabSecret: os.Getenv("BATON_COLLAB_SECRET"), CollabInternalAddr: envOr("BATON_COLLAB_INTERNAL_ADDR", "127.0.0.1:8082"),
		DatabaseURL:         os.Getenv("BATON_DATABASE_URL"),
		Env:                 envOr("BATON_ENV", "development"),
		Host:                envOr("BATON_HOST", "127.0.0.1"),
		JWTSecret:           []byte(os.Getenv("BATON_JWT_SECRET")),
		AllowedEmails:       parseAllowlist(os.Getenv("BATON_ALLOWED_EMAILS")),
		AllowedEmailDomains: parseAllowlist(os.Getenv("BATON_ALLOWED_EMAIL_DOMAINS")),
		AssistLLMBaseURL:    os.Getenv("BATON_ASSIST_LLM_BASE_URL"),
		AssistLLMModel:      os.Getenv("BATON_ASSIST_LLM_MODEL"),
		AssistLLMAPIKey:     os.Getenv("BATON_ASSIST_LLM_API_KEY"),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("BATON_DATABASE_URL is required")
	}
	if len(cfg.JWTSecret) < 32 {
		return Config{}, errors.New("BATON_JWT_SECRET is required and must be at least 32 bytes")
	}

	appURL, err := parseOrigin(envOr("BATON_APP_URL", "http://127.0.0.1:3000"))
	if err != nil {
		return Config{}, fmt.Errorf("BATON_APP_URL: %w", err)
	}
	cfg.AppURL = appURL
	for entry := range strings.SplitSeq(os.Getenv("BATON_ALLOWED_ORIGINS"), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		origin, err := parseOrigin(entry)
		if err != nil {
			return Config{}, fmt.Errorf("BATON_ALLOWED_ORIGINS: %w", err)
		}
		cfg.AllowedOrigins = append(cfg.AllowedOrigins, Origin(origin))
	}

	switch cfg.Env {
	case "development":
		cfg.DevVerificationCode = os.Getenv("BATON_DEV_VERIFICATION_CODE")
		if cfg.DevVerificationCode != "" {
			if !verificationCodePattern.MatchString(cfg.DevVerificationCode) {
				return Config{}, errors.New("BATON_DEV_VERIFICATION_CODE must be six digits")
			}
			const localOnly = "%s must use a loopback host because the fixed code lets anyone sign in as anyone. Set BATON_ENV=production"
			if !IsLoopbackHost(cfg.Host) {
				return Config{}, fmt.Errorf(localOnly, "BATON_HOST")
			}
			if !IsLoopbackHost(cfg.AppURL.Hostname()) {
				return Config{}, fmt.Errorf(localOnly, "BATON_APP_URL")
			}
		}
	case "production":
	default:
		return Config{}, errors.New("BATON_ENV must be development or production")
	}

	cfg.Port, err = strconv.Atoi(envOr("BATON_PORT", "8080"))
	if err != nil {
		return Config{}, fmt.Errorf("parse BATON_PORT: %w", err)
	}
	cfg.AllowSignup, err = strconv.ParseBool(envOr("BATON_ALLOW_SIGNUP", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("parse BATON_ALLOW_SIGNUP: %w", err)
	}
	cfg.AuthTokenTTL, err = parseTokenTTL(envOr("BATON_AUTH_TOKEN_TTL", "720h"))
	if err != nil {
		return Config{}, fmt.Errorf("parse BATON_AUTH_TOKEN_TTL: %w", err)
	}
	cfg.StorageDir, err = filepath.Abs(envOr("BATON_STORAGE_DIR", "./data/storage"))
	if err != nil {
		return Config{}, fmt.Errorf("resolve BATON_STORAGE_DIR: %w", err)
	}
	cfg.CLIDistDir, err = filepath.Abs(envOr("BATON_CLI_DIST_DIR", "./bin/dist"))
	if err != nil {
		return Config{}, fmt.Errorf("resolve BATON_CLI_DIST_DIR: %w", err)
	}
	cfg.MaxUploadMB, err = strconv.Atoi(envOr("BATON_MAX_UPLOAD_MB", "25"))
	if err != nil || cfg.MaxUploadMB < 1 || cfg.MaxUploadMB > 1024 {
		return Config{}, errors.New("BATON_MAX_UPLOAD_MB must be an integer from 1 to 1024")
	}

	cfg.SMTPHost = strings.TrimSpace(os.Getenv("BATON_SMTP_HOST"))
	cfg.SMTPPort, err = strconv.Atoi(envOr("BATON_SMTP_PORT", "587"))
	if err != nil || cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
		return Config{}, errors.New("BATON_SMTP_PORT must be an integer from 1 to 65535")
	}
	cfg.SMTPUser = strings.TrimSpace(os.Getenv("BATON_SMTP_USER"))
	cfg.SMTPPass = os.Getenv("BATON_SMTP_PASS")
	cfg.SMTPFrom = strings.TrimSpace(os.Getenv("BATON_SMTP_FROM"))

	cfg.ResendAPIKey = strings.TrimSpace(os.Getenv("BATON_RESEND_API_KEY"))
	cfg.ResendAPIURL = strings.TrimRight(strings.TrimSpace(envOr("BATON_RESEND_API_URL", "https://api.resend.com")), "/")

	cfg.GitHubClientID = strings.TrimSpace(os.Getenv("BATON_GITHUB_CLIENT_ID"))
	cfg.GitHubClientSecret = strings.TrimSpace(os.Getenv("BATON_GITHUB_CLIENT_SECRET"))
	cfg.GitHubBaseURL = strings.TrimRight(strings.TrimSpace(envOr("BATON_GITHUB_BASE_URL", "https://github.com")), "/")
	cfg.GitHubAPIURL = strings.TrimRight(strings.TrimSpace(envOr("BATON_GITHUB_API_URL", "https://api.github.com")), "/")

	cfg.OIDCIssuerURL = strings.TrimRight(strings.TrimSpace(os.Getenv("BATON_OIDC_ISSUER_URL")), "/")
	cfg.OIDCClientID = strings.TrimSpace(os.Getenv("BATON_OIDC_CLIENT_ID"))
	cfg.OIDCClientSecret = strings.TrimSpace(os.Getenv("BATON_OIDC_CLIENT_SECRET"))
	cfg.OIDCDisplayName = strings.TrimSpace(envOr("BATON_OIDC_DISPLAY_NAME", "SSO"))

	emailCodeLogin, err := strconv.ParseBool(envOr("BATON_EMAIL_CODE_LOGIN", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("parse BATON_EMAIL_CODE_LOGIN: %w", err)
	}
	cfg.DisableEmailCodeLogin = !emailCodeLogin
	if cfg.DisableEmailCodeLogin && !cfg.GitHubConfigured() && !cfg.OIDCConfigured() {
		return Config{}, errors.New("BATON_EMAIL_CODE_LOGIN=false leaves no way to sign in: also set BATON_OIDC_ISSUER_URL, BATON_OIDC_CLIENT_ID and BATON_OIDC_CLIENT_SECRET, or BATON_GITHUB_CLIENT_ID and BATON_GITHUB_CLIENT_SECRET")
	}

	cfg.AllowPrivateWebhookURLs, err = strconv.ParseBool(envOr("BATON_ALLOW_PRIVATE_WEBHOOK_URLS", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("parse BATON_ALLOW_PRIVATE_WEBHOOK_URLS: %w", err)
	}
	cfg.WeixinILinkBaseURL = strings.TrimRight(strings.TrimSpace(envOr("BATON_WEIXIN_ILINK_BASE_URL", "https://ilinkai.weixin.qq.com")), "/")
	return cfg, nil
}

func parseOrigin(raw string) (url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || strings.ContainsAny(u.Host, "*%") || strings.HasSuffix(u.Host, ":") ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return url.URL{}, errors.New("must be an absolute http or https origin")
	}

	host := u.Hostname()
	if strings.IndexFunc(host, func(r rune) bool { return r > 127 }) >= 0 {
		return url.URL{}, fmt.Errorf("origin %q must use an ASCII hostname (punycode for internationalised names)", raw)
	}
	if strings.ContainsAny(u.Host, "[]") || strings.Contains(host, ":") {
		addr, err := netip.ParseAddr(host)
		hostWithBrackets := strings.TrimSuffix(u.Host, ":"+u.Port())
		if err != nil || !addr.Is6() || hostWithBrackets != "["+browserIPv6(addr)+"]" {
			return url.URL{}, fmt.Errorf("origin %q must use a canonical IPv6 address", raw)
		}
	} else if ipv4HostSuffix.MatchString(host) {
		if addr, err := netip.ParseAddr(host); err != nil || !addr.Is4() {
			return url.URL{}, fmt.Errorf("origin %q must use a canonical IPv4 address", raw)
		}
	}

	u.Host = strings.ToLower(u.Host)
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return url.URL{}, errors.New("contains an invalid port")
		}
		u.Host = strings.TrimSuffix(u.Host, ":"+port)
		if !(u.Scheme == "http" && n == 80 || u.Scheme == "https" && n == 443) {
			u.Host += ":" + strconv.Itoa(n)
		}
	}
	u.Path = ""
	return *u, nil
}

func browserIPv6(addr netip.Addr) string {
	if addr.Is4In6() {
		// Browsers serialize mapped IPv4 addresses with hexadecimal IPv6 pieces.
		octets := addr.As4()
		return fmt.Sprintf("::ffff:%x:%x", binary.BigEndian.Uint16(octets[:2]), binary.BigEndian.Uint16(octets[2:]))
	}
	return addr.String()
}

func Origin(u url.URL) string {
	return u.Scheme + "://" + u.Host
}

func IsLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func parseAllowlist(value string) []string {
	var values []string
	for entry := range strings.SplitSeq(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			values = append(values, strings.ToLower(entry))
		}
	}
	return values
}

func parseTokenTTL(value string) (time.Duration, error) {
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds <= 0 || seconds > math.MaxInt64/int64(time.Second) {
			return 0, errors.New("integer seconds must be positive and fit in a duration")
		}
		return max(time.Duration(seconds)*time.Second, time.Minute), nil
	}

	ttl, err := time.ParseDuration(value)
	if err != nil {
		return 0, err
	}
	return max(ttl, time.Minute), nil
}

const MinCollabSecretBytes = 32

func (cfg Config) CollabEnabled() bool {
	u, err := url.Parse(cfg.CollabURL)
	return len(cfg.CollabSecret) >= MinCollabSecretBytes && err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https")
}
