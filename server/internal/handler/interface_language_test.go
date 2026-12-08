package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestMeInterfaceLanguage(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	check := func(method, payload, expected string) {
		t.Helper()
		resp, body := authRequest(t, client, server, method, "/api/me", payload, csrf)
		var result struct {
			User struct {
				Language string `json:"interface_language"`
			}
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil || resp.StatusCode != http.StatusOK || result.User.Language != expected {
			t.Fatalf("%s /api/me = %d %s (err %v), want language %q", method, resp.StatusCode, body, err, expected)
		}
	}

	check(http.MethodPatch, `{"interface_language":"zh-CN","interface_language_if_unset":true}`, "zh-CN")
	check(http.MethodPatch, `{"interface_language":"en"}`, "en")
	check(http.MethodPatch, `{"interface_language":"zh-CN","interface_language_if_unset":true}`, "en")
	check(http.MethodGet, "", "en")

	for _, invalid := range []string{`"fr"`, "true"} {
		resp, body := authRequest(t, client, server, http.MethodPatch, "/api/me", `{"interface_language":`+invalid+`}`, csrf)
		checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusBadRequest,
			`{"error":{"code":"validation","message":"interface_language must be en or zh-CN","field":"interface_language"}}`)
	}
	resp, _ := authRequest(t, client, server, http.MethodPatch, "/api/me", `{"interface_language":"zh-CN","unknown":true}`, csrf)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown profile field: HTTP %d", resp.StatusCode)
	}
	check(http.MethodGet, "", "en")
}

func TestVerificationEmailLanguage(t *testing.T) {
	t.Parallel()
	type email struct {
		Subject string
		Text    string
	}
	messages := make(chan email, 2)
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message email
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			http.Error(w, "invalid email", http.StatusBadRequest)
			return
		}
		messages <- message
		w.WriteHeader(http.StatusOK)
	}))
	defer resend.Close()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
		cfg.ResendAPIURL, cfg.ResendAPIKey = resend.URL, "test"
	}))
	if _, err := server.Pool.Exec(t.Context(),
		"INSERT INTO users (email, name, interface_language) VALUES ('saved@example.test', 'Saved member', 'zh-CN')"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ address, accept, subject, body string }{
		{"new@example.test", "en-GB,zh-CN;q=0.8", "Your Baton sign-in code", "10 minutes"},
		{"saved@example.test", "en-US", "接力登录验证码", "10 分钟"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/auth/send-code",
			strings.NewReader(fmt.Sprintf(`{"email":%q}`, tc.address)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", tc.accept)
		resp, body := performAuthRequest(t, http.DefaultClient, req, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("send verification code = %d %s", resp.StatusCode, body)
		}
		message := <-messages
		if !strings.Contains(message.Subject, tc.subject) || !strings.Contains(message.Text, tc.body) {
			t.Fatalf("verification email for %s = %+v", tc.address, message)
		}
	}
}

func TestInboxUsesRecipientLanguage(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	const recipient = "recipient@example.test"
	user, err := db.New(f.server.Pool).CreateUser(t.Context(), db.CreateUserParams{Email: recipient, Name: "Recipient"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Pool.Exec(t.Context(), "INSERT INTO members (workspace_id, user_id, role) VALUES ($1, $2, 'member')", f.ws, user.ID); err != nil {
		t.Fatal(err)
	}
	client, csrf := loginClientForEmail(t, f.server, recipient)
	for _, tc := range []struct{ language, summary string }{
		{"zh-CN", "已指派"},
		{"en", "Assigned"},
	} {
		resp, body := authRequest(t, client, f.server, http.MethodPatch, "/api/me", fmt.Sprintf(`{"interface_language":%q}`, tc.language), csrf)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("set language = %d %s", resp.StatusCode, body)
		}
		issueTitle := "Test assignment " + tc.language
		_, issue := f.create(t, fmt.Sprintf(`{"title":%q,"assignee":{"type":"member","id":%q}}`, issueTitle, user.ID.String()))
		resp, body = workspaceResourceRequest(t, client, f.server, f.ws, csrf, http.MethodGet, "/api/inbox", "")
		var result struct {
			Items []struct{ Title string }
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("read recipient inbox = %d %s (err %v)", resp.StatusCode, body, err)
		}
		var identifier string
		if err := json.Unmarshal(issue["identifier"], &identifier); err != nil {
			t.Fatal(err)
		}
		want := tc.summary + " " + identifier + ": " + issueTitle
		for _, item := range result.Items {
			if item.Title == want {
				want = ""
				break
			}
		}
		if want != "" {
			t.Fatalf("inbox titles = %+v, want %q", result.Items, want)
		}
	}
}
