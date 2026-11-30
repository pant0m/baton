package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/protocol"
)

const testSetupToken = "bat_setup_0123456789abcdef0123456789abcdef01234567"

func TestSetupTokenExchange(t *testing.T) {
	for _, tc := range []struct {
		name              string
		environment       bool
		explicitWorkspace bool
		returnedURLs      bool
	}{
		{name: "environment selects exchanged workspace and URLs", environment: true, returnedURLs: true},
		{name: "stdin keeps configured URLs"},
		{name: "explicit workspace overrides exchanged workspace", explicitWorkspace: true, returnedURLs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := testHome(t)
			t.Setenv("BATON_RUN_TOKEN", "")
			t.Setenv("BATON_SETUP_TOKEN", "")
			var exchanged, verified atomic.Int32
			expiresAt := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			profileURL := profileServer(t, testToken, multipleWorkspaceProfile, nil)
			machineName := "setup-test-host"
			if tc.environment {
				var err error
				machineName, err = os.Hostname()
				if err != nil {
					t.Fatal(err)
				}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/daemon/setup/exchange":
					exchanged.Add(1)
					if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+testSetupToken || r.Header.Get("Content-Type") != "application/json" {
						t.Error("invalid setup exchange method or headers")
					}
					var request protocol.SetupExchangeRequest
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.MachineName != machineName {
						t.Errorf("machine name = %q, decode error = %v", request.MachineName, err)
					}
					response := protocol.SetupExchangeResponse{Token: testToken, WorkspaceSlug: "beta", ExpiresAt: &expiresAt}
					if tc.returnedURLs {
						response.ServerURL = profileURL
						response.AppURL = "https://app.baton.test"
					}
					if err := json.NewEncoder(w).Encode(response); err != nil {
						t.Error(err)
					}
				case "/api/me":
					verified.Add(1)
					if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+testToken {
						t.Error("profile request did not use the exchanged PAT")
					}
					_, _ = w.Write([]byte(multipleWorkspaceProfile))
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			args := []string{"setup", "--server-url", srv.URL, "--app-url", "https://original.baton.test", "--no-start"}
			input := " \t" + testSetupToken + " \r\n"
			if tc.environment {
				t.Setenv("BATON_SETUP_TOKEN", input)
				t.Setenv("BATON_TOKEN", otherToken)
				input = ""
			} else {
				args = append(args, "--setup-token", "--machine-name", machineName)
			}
			if tc.explicitWorkspace {
				args = append(args, "--workspace", "alpha")
			}
			out, err := runCLI(t.Context(), Deps{}, input, args...)
			if err != nil {
				t.Fatalf("setup exchange failed: %v", err)
			}
			if exchanged.Load() != 1 || (!tc.returnedURLs && verified.Load() != 1) || (tc.returnedURLs && verified.Load() != 0) {
				t.Fatal("setup did not exchange and verify at the expected servers")
			}
			saved := readTestConfig(t, path)
			wantWorkspace := otherWorkspaceID
			if tc.explicitWorkspace {
				wantWorkspace = workspaceID
			}
			if saved.Token != testToken || saved.TokenExpiresAt == nil || !saved.TokenExpiresAt.Equal(expiresAt) || saved.WorkspaceID != wantWorkspace || saved.AllWorkspaces != !tc.explicitWorkspace {
				t.Fatal("setup did not persist the exchanged credential and workspace settings")
			}
			wantServer, wantApp := srv.URL, "https://original.baton.test"
			if tc.returnedURLs {
				wantServer, wantApp = profileURL, "https://app.baton.test"
			}
			if saved.ServerURL != wantServer || saved.AppURL != wantApp {
				t.Fatalf("saved URLs = %q, %q", saved.ServerURL, saved.AppURL)
			}
			if strings.Contains(out, testSetupToken) || strings.Contains(out, testToken) {
				t.Fatal("setup printed a credential")
			}
			payload, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(payload), testSetupToken) || !strings.Contains(string(payload), `"all_workspaces": true`) && !tc.explicitWorkspace {
				t.Fatal("setup config contains the setup token or lacks all_workspaces")
			}
		})
	}
}

func TestSetupTokenInvalidFormat(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"empty", ""},
		{"wrong prefix", testToken},
		{"uppercase hex", "bat_setup_" + strings.Repeat("A", 40)},
		{"non hex", "bat_setup_" + strings.Repeat("g", 40)},
		{"too short", testSetupToken[:len(testSetupToken)-1]},
		{"too long", testSetupToken + "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHome(t)
			t.Setenv("BATON_SETUP_TOKEN", "")
			t.Setenv("BATON_RUN_TOKEN", "")
			out, err := runCLI(t.Context(), Deps{}, tc.value+"\n", "setup", "--setup-token", "--no-start")
			var usage UsageError
			if ExitCode(err) != ExitUsage || !errors.As(err, &usage) {
				t.Fatalf("invalid setup token: exit = %d, err = %v", ExitCode(err), err)
			}
			if tc.value != "" && strings.Contains(out+err.Error(), tc.value) {
				t.Fatal("invalid setup token was echoed")
			}
		})
	}
}

func TestSetupTokenExchangeErrors(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status, exit int
		body         string
	}{
		{"expired or used", http.StatusUnauthorized, ExitAuth, ""},
		{"forbidden", http.StatusForbidden, ExitAuth, ""},
		{"bad request", http.StatusBadRequest, ExitUsage, ""},
		{"not found", http.StatusNotFound, ExitNotFound, ""},
		{"conflict", http.StatusConflict, ExitGeneral, ""},
		{"server error", http.StatusInternalServerError, ExitGeneral, ""},
		{"malformed JSON", http.StatusOK, ExitGeneral, "{"},
		{"invalid exchanged token", http.StatusOK, ExitAuth, `{"token":"invalid"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := testHome(t)
			t.Setenv("BATON_SETUP_TOKEN", testSetupToken)
			t.Setenv("BATON_RUN_TOKEN", "")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/daemon/setup/exchange" {
					t.Error("failed exchange continued to another API request")
				}
				w.WriteHeader(tc.status)
				body := tc.body
				if body == "" {
					body = `{"error":{"message":"rejected ` + testSetupToken + ` and ` + testToken + `"}}`
				}
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			out, err := runCLI(t.Context(), Deps{}, "", "setup", "--server-url", srv.URL, "--no-start")
			if ExitCode(err) != tc.exit {
				t.Fatalf("exit = %d, want %d, err = %v", ExitCode(err), tc.exit, err)
			}
			var auth AuthError
			var usage UsageError
			if tc.exit == ExitAuth && !errors.As(err, &auth) || tc.exit == ExitUsage && !errors.As(err, &usage) {
				t.Fatal("exchange error did not preserve its error class")
			}
			if strings.Contains(out+err.Error(), testSetupToken) || strings.Contains(out+err.Error(), testToken) {
				t.Fatal("exchange failure exposed a credential")
			}
			if saved := readTestConfig(t, path); saved.Token != "" {
				t.Fatal("failed exchange persisted a credential")
			}
		})
	}
}

func TestSetupTokenFlagConflict(t *testing.T) {
	testHome(t)
	_, err := runCLI(t.Context(), Deps{}, "", "setup", "--token", "--setup-token", "--no-start")
	if ExitCode(err) != ExitUsage || !strings.Contains(err.Error(), "cannot combine --token and --setup-token") {
		t.Fatalf("conflicting flags: exit = %d, err = %v", ExitCode(err), err)
	}
}

func TestSetupTokenExplicitPersonalTokenTakesPrecedence(t *testing.T) {
	path := testHome(t)
	t.Setenv("BATON_SETUP_TOKEN", testSetupToken)
	t.Setenv("BATON_RUN_TOKEN", "")
	srv := profileServer(t, testToken, singleWorkspaceProfile, nil)
	_, err := runCLI(t.Context(), Deps{}, testToken+"\n", "setup", "--token", "--server-url", srv, "--no-start")
	if err != nil {
		t.Fatalf("explicit personal token: %v", err)
	}
	if readTestConfig(t, path).Token != testToken {
		t.Fatal("explicit personal token was not persisted")
	}
}
