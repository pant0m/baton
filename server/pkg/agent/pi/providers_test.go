//go:build unix

package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

var providerSecrets = []string{"secret-oauth-access-123", "secret-oauth-refresh-456", "secret-api-key-789", "parent-run-secret"}

const providerModelsLine = `{"id":"1","type":"response","command":"get_available_models","success":true,"data":{"models":[` +
	`{"provider":"anthropic","id":"opus"},{"provider":"anthropic","id":"sonnet"},{"provider":"openai","id":"gpt"},` +
	`{"provider":"google","id":"gemini"},{"provider":"weird","id":"w"},{"provider":"-flag","id":"x"}]}}`

// providerScript fakes both the model listing RPC and `pi auth check`. Every invocation's
// arguments are appended to log so tests can assert what was (never) passed.
func providerScript(log string) string {
	return `
printf '%s\n' "$*" >> '` + log + `'
test -z "${BATON_RUN_TOKEN-}"
case "$1" in
auth)
  test "$2" = check
  test "$3" = --provider
  test "$5" = --json
  test "$6" = --no-refresh
  test "$#" -eq 6
  test -f "$PI_CODING_AGENT_DIR/auth.json"
  case "$4" in
  anthropic) echo '{"status":"ready","provider":"anthropic","authType":"oauth"}' ;;
  openai) echo 'loading providers'; echo '{"status":"ready","provider":"openai","authType":"api_key"}' ;;
  google)
    echo "stderr detail secret-api-key-789" >&2
    echo '{"status":"not_ready","provider":"google","reason":"Credentials_Not_Configured"}'
    exit 1 ;;
  broken)
    echo '{"status":"invalid","provider":"broken","reason":"token secret-oauth-access-123 rejected","authType":"bearer"}'
    exit 2 ;;
  weird) echo '{"status":"maybe","provider":"weird","authType":"magic","reason":"` + strings.Repeat("x", 65) + `"}' ;;
  crash) echo 'secret-oauth-refresh-456'; exit 3 ;;
  *) exit 9 ;;
  esac ;;
*)
  /bin/cat >/dev/null
  echo '` + stateLine + `'
  echo '` + providerModelsLine + `'
  ;;
esac
`
}

const providerAuthJSON = `{
  "anthropic": {"type":"oauth","access":"secret-oauth-access-123","refresh":"secret-oauth-refresh-456","expires":1767225600000},
  "openai": {"type":"api_key","key":"secret-api-key-789"},
  "broken": {"type":"api_key","key":"secret-api-key-789","expires":1767225600},
  "crash": "secret-api-key-789",
  "bad\nname": {"type":"oauth","access":"secret-oauth-access-123"},
  "": {"type":"oauth"}
}`

func TestProviderStatus(t *testing.T) {
	log := filepath.Join(t.TempDir(), "args.log")
	a := fakePi(t, providerScript(log))
	writeTestFile(t, a.LocalUserConfigDir, "auth.json", providerAuthJSON, 0600)
	t.Setenv("BATON_RUN_TOKEN", "parent-run-secret")

	got, err := a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("ProviderStatus failed: %v", err)
	}
	if got.DefaultModel != "magpie/claude/claude-opus-4-6" || got.CheckedAt.IsZero() || got.CheckedAt.Location() != time.UTC {
		t.Fatalf("response header = %+v", got)
	}
	ms := time.UnixMilli(1767225600000).UTC()
	sec := time.Unix(1767225600, 0).UTC()
	want := []protocol.RuntimeProviderStatus{
		{Provider: "anthropic", Status: "ready", AuthType: "oauth", ExpiresAt: &ms, ModelCount: 2},
		{Provider: "broken", Status: "invalid", AuthType: "api_key", ExpiresAt: &sec},
		{Provider: "crash", Status: "unknown", Reason: "invalid_output"},
		{Provider: "google", Status: "not_ready", Reason: "credentials_not_configured", ModelCount: 1},
		{Provider: "openai", Status: "ready", AuthType: "api_key", ModelCount: 1},
		{Provider: "weird", Status: "unknown", ModelCount: 1},
	}
	if len(got.Providers) != len(want) {
		t.Fatalf("providers = %+v", got.Providers)
	}
	for i, w := range want {
		g := got.Providers[i]
		if g.Provider != w.Provider || g.Status != w.Status || g.AuthType != w.AuthType || g.Reason != w.Reason ||
			g.ModelCount != w.ModelCount || (g.ExpiresAt == nil) != (w.ExpiresAt == nil) ||
			g.ExpiresAt != nil && !g.ExpiresAt.Equal(*w.ExpiresAt) {
			t.Fatalf("provider %d = %+v, want %+v", i, g, w)
		}
	}

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range providerSecrets {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("provider status leaked %q: %s", secret, encoded)
		}
	}
	if !strings.Contains(string(encoded), `"expires_at":"2026-01-01T00:00:00Z"`) {
		t.Fatalf("expiry not encoded: %s", encoded)
	}
	args, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(args), "--credentials") || strings.Contains(string(args), "-flag") {
		t.Fatalf("unexpected arguments passed to Pi:\n%s", args)
	}
	if checks := strings.Count(string(args), "auth check --provider"); checks != len(want) {
		t.Fatalf("ran %d auth checks:\n%s", checks, args)
	}
}

func TestProviderStatusWithoutAuthFileUsesModelProviders(t *testing.T) {
	t.Parallel()
	log := filepath.Join(t.TempDir(), "args.log")
	script := strings.Replace(providerScript(log), `test -f "$PI_CODING_AGENT_DIR/auth.json"`, `test ! -e "$PI_CODING_AGENT_DIR/auth.json"`, 1)
	got, err := fakePi(t, script).ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got.Providers {
		names = append(names, p.Provider)
		if p.ExpiresAt != nil {
			t.Fatalf("unexpected expiry: %+v", p)
		}
	}
	if strings.Join(names, ",") != "anthropic,google,openai,weird" {
		t.Fatalf("providers = %v", names)
	}
}

func TestProviderStatusModelListFailure(t *testing.T) {
	t.Parallel()
	script := `
case "$1" in
auth) echo '{"status":"ready","authType":"api_key"}' ;;
*) /bin/cat >/dev/null; echo 'no providers secret-api-key-789' >&2; exit 2 ;;
esac
`
	a := fakePi(t, script)
	got, err := a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 10 * time.Second})
	if err == nil || got.Providers == nil || len(got.Providers) != 0 {
		t.Fatalf("expected an error without any known providers, got %+v, %v", got, err)
	}

	writeTestFile(t, a.LocalUserConfigDir, "auth.json", `{"openai":{"type":"api_key","key":"secret-api-key-789"}}`, 0600)
	got, err = a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 10 * time.Second})
	if err != nil || len(got.Providers) != 1 || got.Providers[0].Provider != "openai" || got.Providers[0].Status != "ready" ||
		got.Providers[0].ModelCount != 0 || got.DefaultModel != "" {
		t.Fatalf("auth-only providers = %+v, %v", got, err)
	}
}

func TestProviderStatusTimeoutMarksUnknown(t *testing.T) {
	t.Parallel()
	script := `
case "$1" in
auth) exec /bin/sleep 30 ;;
*) /bin/cat >/dev/null; echo '` + providerModelsLine + `' ;;
esac
`
	start := time.Now()
	got, err := fakePi(t, script).ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("timeout not enforced: %v", elapsed)
	}
	if len(got.Providers) != 4 {
		t.Fatalf("providers = %+v", got.Providers)
	}
	for _, p := range got.Providers {
		if p.Status != "unknown" || p.Reason != "timeout" {
			t.Fatalf("provider = %+v", p)
		}
	}
}

func TestReadAuthMetadata(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if got := readAuthMetadata(filepath.Join(dir, "missing.json")); got != nil {
		t.Fatalf("missing file = %v", got)
	}
	writeTestFile(t, dir, "big.json", `{"openai":{"type":"api_key","pad":"`+strings.Repeat("x", maxAuthMetadataBytes)+`"}}`, 0600)
	if got := readAuthMetadata(filepath.Join(dir, "big.json")); got != nil {
		t.Fatalf("oversized file = %v", got)
	}
	writeTestFile(t, dir, "bad.json", `[1,2`, 0600)
	if got := readAuthMetadata(filepath.Join(dir, "bad.json")); got != nil {
		t.Fatalf("malformed file = %v", got)
	}
	writeTestFile(t, dir, "auth.json", `{"a":{"type":"oauth","expires":-5},"b":{"expires":1e300},"c":{"expires":"soon"},"d":{"expires":1700000000.9}}`, 0600)
	got := readAuthMetadata(filepath.Join(dir, "auth.json"))
	if len(got) != 4 || got["a"].Type != "oauth" || got["a"].ExpiresAt != nil || got["b"].ExpiresAt != nil || got["c"].ExpiresAt != nil {
		t.Fatalf("metadata = %+v", got)
	}
	if d := got["d"].ExpiresAt; d == nil || !d.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("seconds expiry = %v", d)
	}
}

func TestSanitizeReason(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"credentials_not_configured": "credentials_not_configured",
		" Token-Expired ":            "token-expired",
		"has space":                  "",
		"sk-ant-123/abc":             "",
		"":                           "",
		strings.Repeat("a", 64):      strings.Repeat("a", 64),
		strings.Repeat("a", 65):      "",
		"ünicode":                    "",
	} {
		if got := sanitizeReason(in); got != want {
			t.Errorf("sanitizeReason(%q) = %q, want %q", in, got, want)
		}
	}
}
