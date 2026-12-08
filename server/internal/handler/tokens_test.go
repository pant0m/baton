package handler_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

const tokenDay = 24 * time.Hour
const tokenPayload = `{"name":"  Laptop  "}`

type createdAccessToken struct {
	ID        uuid.UUID
	Name      string
	Token     string
	Prefix    string
	ExpiresAt *time.Time `json:"expires_at"`
	CreatedAt time.Time  `json:"created_at"`
}

func createAccessToken(t *testing.T, server *testutil.Server, client *http.Client, csrf, payload string) createdAccessToken {
	t.Helper()
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/tokens", payload, csrf)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/tokens = %d, want 201", resp.StatusCode)
	}
	var token createdAccessToken
	if err := json.Unmarshal([]byte(body), &token); err != nil ||
		token.ID == uuid.Nil || len(token.Token) != 44 || token.Prefix != token.Token[:12] || token.CreatedAt.IsZero() {
		t.Fatal("invalid create-token response")
	}
	assertTokenJSONFields(t, json.RawMessage(body), "id", "name", "token", "prefix", "expires_at", "created_at")
	return token
}

func assertTokenJSONFields(t *testing.T, body json.RawMessage, fields ...string) {
	t.Helper()
	var data map[string]json.RawMessage
	if err := json.Unmarshal(body, &data); err != nil || len(data) != len(fields) {
		t.Fatalf("expected JSON object with fields %v", fields)
	}
	for _, field := range fields {
		if _, ok := data[field]; !ok {
			t.Errorf("JSON response is missing %q", field)
		}
	}
}

func tokenAuthorizationRequest(t *testing.T, server *testutil.Server, client *http.Client, method, path, authorization, payload string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", authorization)
	return performAuthRequest(t, client, req, "")
}

func bearerRequest(t *testing.T, server *testutil.Server, method, path, token, payload string) (*http.Response, string) {
	t.Helper()
	return tokenAuthorizationRequest(t, server, http.DefaultClient, method, path, "Bearer "+token, payload)
}

func assertTokenError(t *testing.T, resp *http.Response, body string, status int, code, field string) {
	t.Helper()
	var data struct {
		Error struct {
			Code  string
			Field string
		}
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || resp.StatusCode != status ||
		data.Error.Code != code || data.Error.Field != field {
		t.Fatalf("response = %d, code %q, field %q, want %d, code %q, field %q",
			resp.StatusCode, data.Error.Code, data.Error.Field, status, code, field)
	}
}

func TestBearerTokenAuthenticates(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}
	resp, body := bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	var me struct {
		User struct{ ID uuid.UUID }
	}
	if err := json.Unmarshal([]byte(body), &me); err != nil || resp.StatusCode != http.StatusOK || me.User.ID != user.ID {
		t.Fatalf("GET /api/me = %d with user %v, want 200 with %v", resp.StatusCode, me.User.ID, user.ID)
	}
}

func TestBearerWritesNeedNoCSRF(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	resp, body := bearerRequest(t, server, http.MethodPatch, "/api/me", token.Token, `{"name":"New Name"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"name":"New Name"`) {
		t.Fatalf("PATCH /api/me = %d, want 200 with updated name", resp.StatusCode)
	}
}

func TestDefaultExpiryIs90Days(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	assertTokenExpiry(t, token.ExpiresAt, server.Clock.Now().Add(90*tokenDay))
	if token.Name != "Laptop" {
		t.Error("token name was not trimmed")
	}
}

func assertTokenExpiry(t *testing.T, got *time.Time, want time.Time) {
	t.Helper()
	if got == nil || !got.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", got, want)
	}
}

func TestExpiryOptions(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	for _, test := range []struct {
		value string
		days  int
	}{
		{"30", 30}, {"90", 90}, {"365", 365}, {"null", 0},
		{"7", -1}, {"0", -1}, {`"30"`, -1}, {"30.5", -1},
	} {
		t.Run(test.value, func(t *testing.T) {
			payload := `{"name":"Laptop","expires_in_days":` + test.value + `}`
			if test.days < 0 {
				resp, body := authRequest(t, client, server, http.MethodPost, "/api/tokens", payload, csrf)
				assertTokenError(t, resp, body, http.StatusBadRequest, "validation", "expires_in_days")
				return
			}
			token := createAccessToken(t, server, client, csrf, payload)
			if test.days == 0 {
				if token.ExpiresAt != nil {
					t.Fatal("expected null expiry")
				}
			} else {
				assertTokenExpiry(t, token.ExpiresAt, server.Clock.Now().Add(time.Duration(test.days)*tokenDay))
			}
		})
	}
}

func TestExpiredTokenIs401(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, `{"name":"Laptop","expires_in_days":30}`)
	server.Clock.Advance(31 * tokenDay)
	resp, body := bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	assertTokenError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}

func TestRevokedTokenIs401(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	revokeAccessToken(t, server, client, csrf, token.ID)
	resp, body := bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	assertTokenError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}

func TestUnknownOrMalformedBearerIs401(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	for _, header := range []string{"Bearer bat_deadbeef", "Bearer ", "Basic x", "Bearer bat_" + strings.Repeat("a", 40)} {
		t.Run(header, func(t *testing.T) {
			resp, body := tokenAuthorizationRequest(t, server, http.DefaultClient, http.MethodGet, "/api/me", header, "")
			assertTokenError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
		})
	}
}

func TestNonBearerAuthorizationUsesCookie(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, _ := loginClient(t, server)
	for _, header := range []string{"Basic x", "@@@"} {
		t.Run(header, func(t *testing.T) {
			resp, body := tokenAuthorizationRequest(t, server, client, http.MethodGet, "/api/me", header, "")
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"email":"alice@x.com"`) {
				t.Errorf("GET /api/me = %d, want 200 with the session user", resp.StatusCode)
			}

			resp, body = tokenAuthorizationRequest(t, server, client, http.MethodPatch, "/api/me", header, `{"name":"Changed"}`)
			assertTokenError(t, resp, body, http.StatusForbidden, "csrf", "")
		})
	}
}

func TestInvalidBearerDoesNotFallBackToCookie(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, _ := loginClient(t, server)
	for _, header := range []string{"Bearer", "Bearer\tbat_deadbeef", "Bearer bat_" + strings.Repeat("a", 40)} {
		t.Run(header, func(t *testing.T) {
			resp, body := tokenAuthorizationRequest(t, server, client, http.MethodGet, "/api/me", header, "")
			assertTokenError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
		})
	}
}

func TestMultipleAuthorizationHeadersAreUnauthorized(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, _ := loginClient(t, server)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Add("Authorization", "Basic x")
	req.Header.Add("Authorization", "Basic y")
	resp, body := performAuthRequest(t, client, req, "")
	assertTokenError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}

func TestBearerSchemeCaseAndSpacing(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	for _, scheme := range []string{"bearer ", "Bearer  "} {
		resp, _ := tokenAuthorizationRequest(t, server, http.DefaultClient, http.MethodGet, "/api/me", scheme+token.Token, "")
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET /api/me with scheme %q = %d, want 200", scheme, resp.StatusCode)
		}
	}
}

func assertTokenCount(t *testing.T, server *testutil.Server, email string, want int) {
	t.Helper()
	var count int
	err := server.Pool.QueryRow(t.Context(), `
		SELECT count(*) FROM access_tokens
		WHERE user_id = (SELECT id FROM users WHERE email = $1)
	`, email).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Errorf("access token count for %s = %d, want %d", email, count, want)
	}
}

func TestCreateTokenRequiresSession(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)

	resp, body := bearerRequest(t, server, http.MethodPost, "/api/tokens", token.Token, `{"name":"New token","expires_in_days":null}`)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST /api/tokens with Bearer = %d, want 403", resp.StatusCode)
	} else {
		checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusForbidden,
			`{"error":{"code":"session_required","message":"creating a token requires a signed-in session"}}`)
	}
	assertTokenCount(t, server, "alice@x.com", 1)
}

func TestCookieTokenWritesRequireCSRF(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	t.Run("create", func(t *testing.T) {
		resp, body := authRequest(t, client, server, http.MethodPost, "/api/tokens", tokenPayload, "")
		assertTokenError(t, resp, body, http.StatusForbidden, "csrf", "")
		assertTokenCount(t, server, "alice@x.com", 0)
	})

	token := createAccessToken(t, server, client, csrf, tokenPayload)
	t.Run("revoke", func(t *testing.T) {
		resp, body := authRequest(t, client, server, http.MethodDelete, "/api/tokens/"+token.ID.String(), "", "")
		assertTokenError(t, resp, body, http.StatusForbidden, "csrf", "")
		resp, _ = bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/me after rejected revocation = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("renew", func(t *testing.T) {
		resp, body := authRequest(t, client, server, http.MethodPost, "/api/tokens/renew", "", "")
		assertTokenError(t, resp, body, http.StatusForbidden, "csrf", "")
	})
}

func revokeAccessToken(t *testing.T, server *testutil.Server, client *http.Client, csrf string, id uuid.UUID) {
	t.Helper()
	resp, body := authRequest(t, client, server, http.MethodDelete, "/api/tokens/"+id.String(), "", csrf)
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("DELETE /api/tokens/{id} = %d, want 204 with empty body", resp.StatusCode)
	}
}

func TestListNeverReturnsPlaintext(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodGet, "/api/tokens", "", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"tokens":[]}`)
	active := createAccessToken(t, server, client, csrf, tokenPayload)
	revoked := createAccessToken(t, server, client, csrf, tokenPayload)
	revokeAccessToken(t, server, client, csrf, revoked.ID)

	resp, _ = bearerRequest(t, server, http.MethodGet, "/api/me", active.Token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me = %d, want 200", resp.StatusCode)
	}
	var listed struct {
		Tokens []json.RawMessage
	}
	for deadline := time.Now().Add(2 * time.Second); ; {
		resp, body = authRequest(t, client, server, http.MethodGet, "/api/tokens", "", "")
		if err := json.Unmarshal([]byte(body), &listed); err != nil || resp.StatusCode != http.StatusOK || len(listed.Tokens) != 1 {
			t.Fatalf("GET /api/tokens = %d, want 200 with just the active token", resp.StatusCode)
		}
		assertTokenJSONFields(t, listed.Tokens[0], "id", "name", "prefix", "expires_at", "last_used_at", "created_at")
		if strings.Contains(body, active.Token) || strings.Contains(body, revoked.Token) {
			t.Fatal("plaintext token appeared in list response")
		}
		var entry struct {
			createdAccessToken
			LastUsedAt *time.Time `json:"last_used_at"`
		}
		if err := json.Unmarshal(listed.Tokens[0], &entry); err != nil ||
			entry.ID != active.ID || entry.Name != active.Name || entry.Prefix != active.Prefix ||
			!entry.CreatedAt.Equal(active.CreatedAt) {
			t.Fatal("listed token metadata did not match the active token")
		}
		assertTokenExpiry(t, entry.ExpiresAt, server.Clock.Now().Add(90*tokenDay))
		if entry.LastUsedAt != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("last_used_at was still null after authentication")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDeleteWithNonUUIDIs400(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodDelete, "/api/tokens/not-a-uuid", "", csrf)
	assertTokenError(t, resp, body, http.StatusBadRequest, "validation", "id")
}

func loginOtherTokenUser(t *testing.T, server *testutil.Server) (*http.Client, string) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	resp, _ := authRequest(t, client, server, http.MethodPost, "/api/auth/send-code", `{"email":"bob@x.com"}`, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send-code = %d, want 200", resp.StatusCode)
	}
	resp, _ = authRequest(t, client, server, http.MethodPost, "/api/auth/verify-code", `{"email":"bob@x.com","code":"888888"}`, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify-code = %d, want 200", resp.StatusCode)
	}
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "baton_csrf" && cookie.Value != "" {
			return client, cookie.Value
		}
	}
	t.Fatal("missing CSRF cookie")
	return nil, ""
}

func TestDeleteSomeoneElsesTokenIs404(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	owner, ownerCSRF := loginClient(t, server)
	token := createAccessToken(t, server, owner, ownerCSRF, tokenPayload)
	other, otherCSRF := loginOtherTokenUser(t, server)
	for _, id := range []uuid.UUID{token.ID, uuid.New()} {
		resp, body := authRequest(t, other, server, http.MethodDelete, "/api/tokens/"+id.String(), "", otherCSRF)
		assertTokenError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	resp, _ := bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me after failed revocation = %d, want 200", resp.StatusCode)
	}
	resp, body := authRequest(t, other, server, http.MethodGet, "/api/tokens", "", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"tokens":[]}`)
}

func renewAccessToken(t *testing.T, server *testutil.Server, token string) *time.Time {
	t.Helper()
	resp, body := bearerRequest(t, server, http.MethodPost, "/api/tokens/renew", token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/tokens/renew = %d, want 200", resp.StatusCode)
	}
	assertTokenJSONFields(t, json.RawMessage(body), "expires_at")
	var data struct {
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatal("invalid renew-token response")
	}
	return data.ExpiresAt
}

func TestRenewExtendsOnlyNearExpiry(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	originalExpiry := server.Clock.Now().Add(90 * tokenDay)
	server.Clock.Advance(10 * tokenDay)
	assertTokenExpiry(t, renewAccessToken(t, server, token.Token), originalExpiry)
	server.Clock.Advance(73 * tokenDay)
	assertTokenExpiry(t, renewAccessToken(t, server, token.Token), originalExpiry)
	server.Clock.Advance(2 * tokenDay)
	assertTokenExpiry(t, renewAccessToken(t, server, token.Token), server.Clock.Now().Add(90*tokenDay))
	server.Clock.Advance(6 * tokenDay)
	resp, _ := bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me after original expiry = %d, want 200", resp.StatusCode)
	}
}

func TestRenewLeavesNeverExpiringTokenAlone(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, `{"name":"Laptop","expires_in_days":null}`)
	if expires := renewAccessToken(t, server, token.Token); expires != nil {
		t.Fatalf("expiry after renewal = %v, want null", expires)
	}
}

func TestRenewWithCookieIs400(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/tokens/renew", "", csrf)
	assertTokenError(t, resp, body, http.StatusBadRequest, "validation", "token")
}

func TestPlaintextIsNotStored(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	var hash, prefix, record string
	err := server.Pool.QueryRow(t.Context(), `
		SELECT token_hash, token_prefix, to_jsonb(access_tokens)::text
		FROM access_tokens WHERE id = $1
	`, token.ID).Scan(&hash, &prefix, &record)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(token.Token))
	if hash != hex.EncodeToString(digest[:]) || prefix != token.Token[:12] || strings.Contains(record, token.Token) {
		t.Fatal("stored token did not contain only the expected hash and prefix as credentials")
	}
	resp, _ := bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me = %d, want 200", resp.StatusCode)
	}
	if strings.Contains(server.Logs.String(), token.Token) {
		t.Fatal("plaintext token appeared in server logs")
	}
}

func TestBearerTakesPrecedenceOverRenewableCookie(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.AuthTokenTTL = 2 * time.Hour
	}))
	owner, csrf := loginClient(t, server)
	token := createAccessToken(t, server, owner, csrf, tokenPayload)
	other, _ := loginOtherTokenUser(t, server)
	server.Clock.Advance(90 * time.Minute)

	resp, body := tokenAuthorizationRequest(t, server, other, http.MethodPatch, "/api/me",
		"Bearer "+token.Token, `{"name":"Bearer Owner"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /api/me with both credentials = %d, want 200 without CSRF", resp.StatusCode)
	}
	if len(resp.Header.Values("Set-Cookie")) != 0 {
		t.Error("Bearer authentication issued a cookie")
	}
	if !strings.Contains(body, `"email":"alice@x.com"`) {
		t.Error("PATCH /api/me used the cookie identity")
	}

	resp, body = tokenAuthorizationRequest(t, server, other, http.MethodGet, "/api/me", "Bearer bat_deadbeef", "")
	assertTokenError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	if len(resp.Header.Values("Set-Cookie")) != 0 {
		t.Error("invalid Bearer credentials issued a cookie")
	}
}

func TestCreateTokenValidatesName(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	for _, name := range []string{"", "  ", strings.Repeat("界", 81)} {
		data, err := json.Marshal(map[string]string{"name": name})
		if err != nil {
			t.Fatal(err)
		}
		resp, body := authRequest(t, client, server, http.MethodPost, "/api/tokens", string(data), csrf)
		assertTokenError(t, resp, body, http.StatusBadRequest, "validation", "name")
	}
}

func TestCreateTokenRejectsControlCharactersInName(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	for _, name := range []string{`"Lap\u0000top"`, `"Lap\u0085top"`, `"Laptop\t"`} {
		t.Run(name, func(t *testing.T) {
			resp, body := authRequest(t, client, server, http.MethodPost, "/api/tokens", `{"name":`+name+`}`, csrf)
			assertTokenError(t, resp, body, http.StatusBadRequest, "validation", "name")
		})
	}
	assertTokenCount(t, server, "alice@x.com", 0)
}

func TestCreateTokenAccepts80NonASCIIRunes(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	name := strings.Repeat("界", 80)
	token := createAccessToken(t, server, client, csrf, `{"name":"`+name+`"}`)
	if token.Name != name {
		t.Errorf("token name = %q, want %q", token.Name, name)
	}
}

func TestBearerTouchTimeoutDoesNotFailRequest(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)

	tx, err := server.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "SELECT id FROM access_tokens WHERE id = $1 FOR UPDATE", token.ID); err != nil {
		t.Fatal(err)
	}

	resp, _ := bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me with blocked touch = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(server.Logs.String(), "update access token last used time") {
		t.Error("blocked touch did not log its failure")
	}
}
