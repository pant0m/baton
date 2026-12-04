package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWhoamiShowsTimezoneWhenSetOrUnset(t *testing.T) {
	path := testHome(t)
	profileWithTZ := `{"user":{"id":"user-1","name":"Ada","email":"ada@example.test","timezone":"Asia/Shanghai"},"workspaces":[{"id":"` + workspaceID + `","name":"Alpha Team","slug":"alpha"}]}`
	server := profileServer(t, testToken, profileWithTZ, nil)
	writeTestConfig(t, path, Config{ServerURL: server, Token: testToken, WorkspaceID: workspaceID})
	out, err := runCLI(t.Context(), Deps{}, "", "whoami")
	if err != nil || !strings.Contains(out, "Timezone: Asia/Shanghai") {
		t.Fatalf("whoami with timezone = %q, %v", out, err)
	}

	profileNoTZ := `{"user":{"id":"user-1","name":"Ada","email":"ada@example.test","timezone":null},"workspaces":[{"id":"` + workspaceID + `","name":"Alpha Team","slug":"alpha"}]}`
	server2 := profileServer(t, testToken, profileNoTZ, nil)
	writeTestConfig(t, path, Config{ServerURL: server2, Token: testToken, WorkspaceID: workspaceID})
	out, err = runCLI(t.Context(), Deps{}, "", "whoami")
	if err != nil || !strings.Contains(out, "Timezone: not set") {
		t.Fatalf("whoami without timezone = %q, %v", out, err)
	}
}

func TestMeCommandShowSetAndClearTimezone(t *testing.T) {
	path := testHome(t)
	var currentTZ *string
	var lastPatchBody string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{
					"id": "user-1", "name": "Ada", "email": "ada@example.test", "timezone": currentTZ,
				},
				"workspaces": []map[string]any{{"id": workspaceID, "name": "Alpha Team", "slug": "alpha"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/me":
			var raw map[string]any
			if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			encoded, _ := json.Marshal(raw)
			lastPatchBody = string(encoded)
			tzVal, ok := raw["timezone"]
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if tzVal == nil {
				currentTZ = nil
			} else if s, ok := tzVal.(string); ok {
				if s == "Mars/Olympus" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"code":"validation","field":"timezone","message":"timezone must be a valid IANA timezone"}}`))
					return
				}
				currentTZ = &s
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{
					"id": "user-1", "name": "Ada", "email": "ada@example.test", "timezone": currentTZ,
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	writeTestConfig(t, path, Config{ServerURL: server.URL, Token: testToken})

	// Show profile (unset timezone) in table and JSON formats.
	out, err := runCLI(t.Context(), Deps{}, "", "me")
	if err != nil || !strings.Contains(out, "Ada") || !strings.Contains(out, "TIMEZONE") || !strings.Contains(out, "-") {
		t.Fatalf("baton me = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "me", "--output", "json")
	if err != nil || !strings.Contains(out, `"timezone":null`) {
		t.Fatalf("baton me --output json = %q, %v", out, err)
	}

	// Set timezone.
	out, err = runCLI(t.Context(), Deps{}, "", "me", "--timezone", "Asia/Shanghai", "--output", "json")
	if err != nil || lastPatchBody != `{"timezone":"Asia/Shanghai"}` || !strings.Contains(out, `"timezone":"Asia/Shanghai"`) {
		t.Fatalf("baton me --timezone = %q, patch=%s, err=%v", out, lastPatchBody, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "me")
	if err != nil || !strings.Contains(out, "Asia/Shanghai") {
		t.Fatalf("baton me table after set = %q, %v", out, err)
	}

	// Clear timezone.
	out, err = runCLI(t.Context(), Deps{}, "", "me", "--clear-timezone", "--output", "json")
	if err != nil || lastPatchBody != `{"timezone":null}` || !strings.Contains(out, `"timezone":null`) {
		t.Fatalf("baton me --clear-timezone = %q, patch=%s, err=%v", out, lastPatchBody, err)
	}

	// Reject conflicting flags and empty --timezone.
	if _, err := runCLI(t.Context(), Deps{}, "", "me", "--timezone", "UTC", "--clear-timezone"); err == nil || ExitCode(err) != ExitUsage {
		t.Fatalf("conflicting flags err = %v (code %d), want ExitUsage", err, ExitCode(err))
	}
	if _, err := runCLI(t.Context(), Deps{}, "", "me", "--timezone", "   "); err == nil || ExitCode(err) != ExitUsage {
		t.Fatalf("empty timezone err = %v (code %d), want ExitUsage", err, ExitCode(err))
	}

	// Server validation error surfaces as ExitUsage.
	if _, err := runCLI(t.Context(), Deps{}, "", "me", "--timezone", "Mars/Olympus"); err == nil || ExitCode(err) != ExitUsage || !strings.Contains(err.Error(), "timezone") {
		t.Fatalf("server validation err = %v (code %d), want ExitUsage mentioning timezone", err, ExitCode(err))
	}
}
