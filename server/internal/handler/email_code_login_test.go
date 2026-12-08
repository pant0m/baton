package handler_test

import (
	"net/http"
	"testing"

	"baton/server/internal/config"
)

func TestTurningOffEmailCodeSignInRefusesCodesButNotAccountDeletion(t *testing.T) {
	t.Parallel()
	provider := newFakeOIDCProvider(t)
	off := oidcServer(t, provider.URL, func(cfg *config.Config) { cfg.DisableEmailCodeLogin = true })
	resp, body := authRequest(t, http.DefaultClient, off, http.MethodGet, "/api/auth/providers", "", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK,
		`{"email_code":false,"providers":[{"id":"oidc","name":"Company SSO"}]}`)

	// The fixed development code does not get past the switch either.
	resp, body = authRequest(t, http.DefaultClient, off, http.MethodPost, "/api/auth/send-code", `{"email":"alice@x.com"}`, "")
	assertStatusError(t, resp, body, http.StatusForbidden, "email_code_disabled", "")
	resp, body = authRequest(t, http.DefaultClient, off, http.MethodPost, "/api/auth/verify-code", `{"email":"alice@x.com","code":"888888"}`, "")
	assertStatusError(t, resp, body, http.StatusForbidden, "email_code_disabled", "")

	// A signed-in person still confirms account deletion with a code sent to their email.
	offClient, offCSRF := signInWithOIDC(t, provider, off.URL)
	resp, body = authRequest(t, offClient, off, http.MethodPost, "/api/me/deletion/code", `{"email":"sso-member@corp.example"}`, offCSRF)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deletion code with email sign-in off = %d %s", resp.StatusCode, body)
	}
}
