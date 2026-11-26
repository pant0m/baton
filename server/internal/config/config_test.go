package config_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/internal/config"
)

func setConfigEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"BATON_ENV", "BATON_HOST", "BATON_PORT", "BATON_APP_URL",
		"BATON_DEV_VERIFICATION_CODE", "BATON_ALLOW_SIGNUP",
		"BATON_ALLOWED_EMAILS", "BATON_ALLOWED_EMAIL_DOMAINS",
		"BATON_AUTH_TOKEN_TTL",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("BATON_DATABASE_URL", "postgres://localhost/baton")
	t.Setenv("BATON_JWT_SECRET", strings.Repeat("x", 32))
}

func TestLoadRequiresDatabaseURLAndSecret(t *testing.T) {
	for _, name := range []string{"BATON_DATABASE_URL", "BATON_JWT_SECRET"} {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv(name, "")
			if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("Load() error = %v, want an error mentioning %s", err, name)
			}
		})
	}
}

func TestLoadRejectsShortSecret(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BATON_JWT_SECRET", strings.Repeat("x", 31))
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_JWT_SECRET") {
		t.Fatalf("Load() error = %v, want an error mentioning BATON_JWT_SECRET", err)
	}
}

func TestLoadDefaults(t *testing.T) {
	setConfigEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != "postgres://localhost/baton" {
		t.Errorf("DatabaseURL = %q, want postgres://localhost/baton", cfg.DatabaseURL)
	}
	if len(cfg.JWTSecret) != 32 {
		t.Errorf("JWTSecret length = %d, want 32", len(cfg.JWTSecret))
	}
	if cfg.Env != "development" || cfg.Host != "127.0.0.1" || cfg.Port != 8080 {
		t.Errorf("Env, Host, Port = %q, %q, %d, want development, 127.0.0.1, 8080", cfg.Env, cfg.Host, cfg.Port)
	}
	if cfg.AppURL != "http://localhost:3000" {
		t.Errorf("AppURL = %q, want http://localhost:3000", cfg.AppURL)
	}
	if cfg.DevVerificationCode != "888888" || !cfg.AllowSignup {
		t.Errorf("DevVerificationCode, AllowSignup = %q, %t, want 888888, true", cfg.DevVerificationCode, cfg.AllowSignup)
	}
	if cfg.AuthTokenTTL != 720*time.Hour {
		t.Errorf("AuthTokenTTL = %s, want 720h", cfg.AuthTokenTTL)
	}
	if len(cfg.AllowedEmails) != 0 || len(cfg.AllowedEmailDomains) != 0 {
		t.Error("default email and domain allowlists must be empty")
	}
}

func TestProductionClearsDevCode(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BATON_ENV", "production")
	t.Setenv("BATON_DEV_VERIFICATION_CODE", "123456")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DevVerificationCode != "" {
		t.Error("DevVerificationCode must be empty in production")
	}
}

func TestDevCodeMustBeSixDigits(t *testing.T) {
	for _, code := range []string{"12345", "abcdef"} {
		t.Run(code, func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv("BATON_DEV_VERIFICATION_CODE", code)
			if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_DEV_VERIFICATION_CODE") {
				t.Fatalf("Load() error = %v, want an error mentioning BATON_DEV_VERIFICATION_CODE", err)
			}
		})
	}
}

func TestDevCodeRefusesNonLoopbackHost(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BATON_HOST", "0.0.0.0")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_ENV=production") {
		t.Fatalf("Load() error = %v, want an error mentioning BATON_ENV=production", err)
	}
}

func TestProductionAllowsNonLoopbackHost(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BATON_ENV", "production")
	t.Setenv("BATON_HOST", "0.0.0.0")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "0.0.0.0" {
		t.Errorf("Host = %q, want 0.0.0.0", cfg.Host)
	}
}

func TestAuthTokenTTLParsing(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  time.Duration
	}{
		{"3600", time.Hour},
		{"90m", 90 * time.Minute},
		{"10s", time.Minute},
		{"x", 0},
		{"0", 0},
		{"9223372037", 0},
	} {
		t.Run(tt.value, func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv("BATON_AUTH_TOKEN_TTL", tt.value)
			cfg, err := config.Load()
			if tt.want == 0 {
				if err == nil || !strings.Contains(err.Error(), "BATON_AUTH_TOKEN_TTL") {
					t.Fatalf("Load() error = %v, want an error mentioning BATON_AUTH_TOKEN_TTL", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AuthTokenTTL != tt.want {
				t.Errorf("AuthTokenTTL = %s, want %s", cfg.AuthTokenTTL, tt.want)
			}
		})
	}
}

func TestAllowlistsAreLowercasedAndTrimmed(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BATON_ALLOWED_EMAILS", " A@X.com , b@y.com")
	t.Setenv("BATON_ALLOWED_EMAIL_DOMAINS", " X.COM, y.com , ")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.AllowedEmails, []string{"a@x.com", "b@y.com"}) {
		t.Errorf("AllowedEmails = %v, want [a@x.com b@y.com]", cfg.AllowedEmails)
	}
	if !slices.Equal(cfg.AllowedEmailDomains, []string{"x.com", "y.com"}) {
		t.Errorf("AllowedEmailDomains = %v, want [x.com y.com]", cfg.AllowedEmailDomains)
	}
}
