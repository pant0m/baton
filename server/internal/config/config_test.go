package config_test

import (
	"path/filepath"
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
		"BATON_ALLOWED_EMAILS", "BATON_ALLOWED_ORIGINS", "BATON_ALLOWED_EMAIL_DOMAINS",
		"BATON_AUTH_TOKEN_TTL", "BATON_STORAGE_DIR", "BATON_CLI_DIST_DIR", "BATON_MAX_UPLOAD_MB",
		"BATON_ASSIST_LLM_BASE_URL", "BATON_ASSIST_LLM_MODEL", "BATON_ASSIST_LLM_API_KEY",
		"BATON_EMAIL_CODE_LOGIN", "BATON_GITHUB_CLIENT_ID", "BATON_GITHUB_CLIENT_SECRET",
		"BATON_OIDC_ISSUER_URL", "BATON_OIDC_CLIENT_ID", "BATON_OIDC_CLIENT_SECRET",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("BATON_DATABASE_URL", "postgres://127.0.0.1/baton")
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
	if cfg.DatabaseURL != "postgres://127.0.0.1/baton" {
		t.Errorf("DatabaseURL = %q, want postgres://127.0.0.1/baton", cfg.DatabaseURL)
	}
	if len(cfg.JWTSecret) != 32 {
		t.Errorf("JWTSecret length = %d, want 32", len(cfg.JWTSecret))
	}
	if cfg.Env != "development" || cfg.Host != "127.0.0.1" || cfg.Port != 8080 {
		t.Errorf("Env, Host, Port = %q, %q, %d, want development, 127.0.0.1, 8080", cfg.Env, cfg.Host, cfg.Port)
	}
	if cfg.AppURL.String() != "http://127.0.0.1:3000" {
		t.Errorf("AppURL = %q, want http://127.0.0.1:3000", cfg.AppURL.String())
	}
	if cfg.DevVerificationCode != "" || !cfg.AllowSignup {
		t.Errorf("DevVerificationCode, AllowSignup = %q, %t, want empty, true", cfg.DevVerificationCode, cfg.AllowSignup)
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

func TestLoadRejectsInvalidAppURL(t *testing.T) {
	for _, appURL := range []string{
		"baton.example.com", "https//x", " http://x", "ftp://x", "http://",
		"http://:3000", "https://me@x", "https://*.example", "http://x:", "http://x:99999", "https://x/path", "https://x?", "https://x?q=1", "https://x#", "https://x/#fragment",
	} {
		t.Run(appURL, func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv("BATON_APP_URL", appURL)
			if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_APP_URL") {
				t.Fatalf("Load() error = %v, want an error mentioning BATON_APP_URL", err)
			}
		})
	}
}

func TestDevCodeRefusesNonLoopbackHost(t *testing.T) {
	for variable, value := range map[string]string{
		"BATON_HOST":    "0.0.0.0",
		"BATON_APP_URL": "https://baton.example.com",
	} {
		t.Run(variable, func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv(variable, value)
			t.Setenv("BATON_DEV_VERIFICATION_CODE", "888888")
			_, err := config.Load()
			if err == nil || !strings.Contains(err.Error(), variable) ||
				!strings.Contains(err.Error(), "anyone sign in as anyone") || !strings.Contains(err.Error(), "BATON_ENV=production") {
				t.Fatalf("Load() error = %v, want an explanation mentioning %s and BATON_ENV=production", err, variable)
			}
			t.Setenv("BATON_DEV_VERIFICATION_CODE", "")
			if _, err := config.Load(); err != nil {
				t.Fatalf("Load() without fixed code: %v", err)
			}
		})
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

func TestAttachmentConfig(t *testing.T) {
	setConfigEnv(t)
	cfg, err := config.Load()
	wantDir, absErr := filepath.Abs("./data/storage")
	if err != nil || absErr != nil || cfg.StorageDir != wantDir || cfg.MaxUploadMB != 25 {
		t.Fatalf("defaults: directory %q, limit %d, errors: %v, %v", cfg.StorageDir, cfg.MaxUploadMB, err, absErr)
	}
	t.Setenv("BATON_STORAGE_DIR", "./custom-storage")
	t.Setenv("BATON_MAX_UPLOAD_MB", "1024")
	cfg, err = config.Load()
	wantDir, absErr = filepath.Abs("./custom-storage")
	if err != nil || absErr != nil || cfg.StorageDir != wantDir || cfg.MaxUploadMB != 1024 {
		t.Fatalf("configured: directory %q, limit %d, errors: %v, %v", cfg.StorageDir, cfg.MaxUploadMB, err, absErr)
	}
	for _, limit := range []string{"0", "1025", "1.5"} {
		t.Setenv("BATON_MAX_UPLOAD_MB", limit)
		if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_MAX_UPLOAD_MB") {
			t.Errorf("limit %q: error = %v", limit, err)
		}
	}
}

func TestAllowedOrigins(t *testing.T) {
	setConfigEnv(t)
	cfg, err := config.Load()
	if err != nil || len(cfg.AllowedOrigins) != 0 {
		t.Fatalf("default origins = %v (%v)", cfg.AllowedOrigins, err)
	}
	want := []string{"https://app.example:8443", "http://[::1]:3000", "https://app.example", "http://[::1]"}
	t.Setenv("BATON_ALLOWED_ORIGINS", "https://app.example:8443, http://[::1]:3000, HTTPS://App.Example:443/, HTTP://[::1]:80/")
	cfg, err = config.Load()
	if err != nil || !slices.Equal(cfg.AllowedOrigins, want) {
		t.Fatalf("origins = %v (%v), want %v", cfg.AllowedOrigins, err, want)
	}
	for _, invalid := range []string{
		"*", "https://*.example", "//app.example", "ftp://app.example",
		"https://app.example/path", "https://app.example?",
		"https://app.example#", "https://me@app.example", "https://app.example:99999",
		"https://app.example:", "https://[bad]",
	} {
		t.Setenv("BATON_ALLOWED_ORIGINS", invalid)
		if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_ALLOWED_ORIGINS") {
			t.Errorf("origin %q: got %v, want a configuration error", invalid, err)
		}
	}
}

func TestLoadRejectsNoncanonicalOriginHosts(t *testing.T) {
	for _, variable := range []string{"BATON_APP_URL", "BATON_ALLOWED_ORIGINS"} {
		for _, tc := range []struct{ origin, hint string }{
			{"https://bücher.example", "punycode"},
			{"https://ⓔxample.com", "punycode"},
			{"http://[0:0:0:0:0:0:0:1]:3000", "canonical"},
			{"http://[::ffff:1.2.3.4]", "canonical"},
			{"http://[2001:DB8::1]", "canonical"},
			{"http://127.1", "canonical"},
			{"http://0x7f.0.0.1", "canonical"},
			{"http://0177.0.0.1", "canonical"},
			{"http://127.0.0.1.", "canonical"},
		} {
			t.Run(variable+"/"+tc.origin, func(t *testing.T) {
				setConfigEnv(t)
				value := tc.origin
				if variable == "BATON_ALLOWED_ORIGINS" {
					value = "https://app.example, " + value
				}
				t.Setenv(variable, value)
				_, err := config.Load()
				if err == nil || !strings.Contains(err.Error(), variable) ||
					!strings.Contains(err.Error(), tc.origin) || !strings.Contains(err.Error(), tc.hint) {
					t.Fatalf("Load() = %v, want %s error naming %s with %q", err, variable, tc.origin, tc.hint)
				}
			})
		}
	}
}

func TestLoadAcceptsCanonicalOriginHosts(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BATON_APP_URL", "https://xn--bcher-kva.example")
	origins := []string{"http://127.0.0.1", "http://[::1]:3000", "http://[::ffff:102:304]"}
	t.Setenv("BATON_ALLOWED_ORIGINS", strings.Join(origins, ", "))
	cfg, err := config.Load()
	if err != nil || config.Origin(cfg.AppURL) != "https://xn--bcher-kva.example" || !slices.Equal(cfg.AllowedOrigins, origins) {
		t.Fatalf("Load() origins = %v, %v (%v)", cfg.AppURL, cfg.AllowedOrigins, err)
	}
}

func TestCLIDistDirConfig(t *testing.T) {
	setConfigEnv(t)
	cfg, err := config.Load()
	wantDefault, absErr := filepath.Abs("./bin/dist")
	if err != nil || absErr != nil || cfg.CLIDistDir != wantDefault {
		t.Fatalf("default CLIDistDir = %q, want %q (%v, %v)", cfg.CLIDistDir, wantDefault, err, absErr)
	}
	t.Setenv("BATON_CLI_DIST_DIR", "./custom-dist")
	cfg, err = config.Load()
	wantCustom, absErr := filepath.Abs("./custom-dist")
	if err != nil || absErr != nil || cfg.CLIDistDir != wantCustom {
		t.Fatalf("custom CLIDistDir = %q, want %q (%v, %v)", cfg.CLIDistDir, wantCustom, err, absErr)
	}
}

func TestCollabRequiresBothSettings(t *testing.T) {
	for _, tc := range []struct {
		url, secret string
		enabled     bool
	}{
		{"http://localhost:8081", "", false}, {"", "secret", false}, {"invalid", "secret", false}, {"http://localhost:8081", strings.Repeat("a", 31), false}, {"http://localhost:8081", strings.Repeat("é", 16), true},
	} {
		setConfigEnv(t)
		t.Setenv("BATON_COLLAB_URL", tc.url)
		t.Setenv("BATON_COLLAB_SECRET", tc.secret)
		cfg, err := config.Load()
		if err != nil || cfg.CollabEnabled() != tc.enabled {
			t.Fatalf("collab enabled = %t, want %t, err=%v", cfg.CollabEnabled(), tc.enabled, err)
		}
	}
}

func TestEmailCodeLoginSwitch(t *testing.T) {
	setConfigEnv(t)
	cfg, err := config.Load()
	if err != nil || cfg.DisableEmailCodeLogin {
		t.Fatalf("default DisableEmailCodeLogin = %t, %v; want false", cfg.DisableEmailCodeLogin, err)
	}

	t.Setenv("BATON_EMAIL_CODE_LOGIN", "maybe")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_EMAIL_CODE_LOGIN") {
		t.Fatalf("Load() with an invalid switch = %v", err)
	}

	// Turning it off without a provider would leave nobody able to sign in.
	t.Setenv("BATON_EMAIL_CODE_LOGIN", "false")
	t.Setenv("BATON_OIDC_ISSUER_URL", "https://sso.example.com/realms/corp")
	t.Setenv("BATON_OIDC_CLIENT_ID", "baton")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "BATON_EMAIL_CODE_LOGIN=false") ||
		!strings.Contains(err.Error(), "BATON_OIDC_CLIENT_SECRET") {
		t.Fatalf("Load() without a complete provider = %v", err)
	}
	t.Setenv("BATON_OIDC_CLIENT_SECRET", "secret")
	if cfg, err := config.Load(); err != nil || !cfg.DisableEmailCodeLogin {
		t.Fatalf("Load() with OIDC = %t, %v; want email code sign-in off", cfg.DisableEmailCodeLogin, err)
	}
	t.Setenv("BATON_OIDC_ISSUER_URL", "")
	t.Setenv("BATON_GITHUB_CLIENT_ID", "gh")
	t.Setenv("BATON_GITHUB_CLIENT_SECRET", "gh-secret")
	if cfg, err := config.Load(); err != nil || !cfg.DisableEmailCodeLogin {
		t.Fatalf("Load() with GitHub = %t, %v; want email code sign-in off", cfg.DisableEmailCodeLogin, err)
	}
}
