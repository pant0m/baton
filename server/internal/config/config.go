package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DatabaseURL         string
	Env                 string
	Host                string
	Port                int
	JWTSecret           []byte
	AppURL              string
	DevVerificationCode string
	AllowSignup         bool
	AllowedEmails       []string
	AllowedEmailDomains []string
	AuthTokenTTL        time.Duration
}

var verificationCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:         os.Getenv("BATON_DATABASE_URL"),
		Env:                 envOr("BATON_ENV", "development"),
		Host:                envOr("BATON_HOST", "127.0.0.1"),
		JWTSecret:           []byte(os.Getenv("BATON_JWT_SECRET")),
		AppURL:              envOr("BATON_APP_URL", "http://localhost:3000"),
		AllowedEmails:       parseAllowlist(os.Getenv("BATON_ALLOWED_EMAILS")),
		AllowedEmailDomains: parseAllowlist(os.Getenv("BATON_ALLOWED_EMAIL_DOMAINS")),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("BATON_DATABASE_URL is required")
	}
	if len(cfg.JWTSecret) < 32 {
		return Config{}, errors.New("BATON_JWT_SECRET is required and must be at least 32 bytes")
	}

	switch cfg.Env {
	case "development":
		cfg.DevVerificationCode = envOr("BATON_DEV_VERIFICATION_CODE", "888888")
		if !verificationCodePattern.MatchString(cfg.DevVerificationCode) {
			return Config{}, errors.New("BATON_DEV_VERIFICATION_CODE must be six digits")
		}
		switch cfg.Host {
		case "127.0.0.1", "::1", "localhost":
		default:
			return Config{}, errors.New("anyone can log in with a fixed verification code. Set BATON_ENV=production to listen on a non-loopback address")
		}
	case "production":
	default:
		return Config{}, errors.New("BATON_ENV must be development or production")
	}

	var err error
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
	return cfg, nil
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
