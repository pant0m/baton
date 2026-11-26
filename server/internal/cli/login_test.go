package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loginServer(t *testing.T, configPath string) string {
	t.Helper()
	server := profileServer(t, testToken, singleWorkspaceProfile, nil)
	writeTestConfig(t, configPath, Config{ServerURL: server})
	return server
}

func callbackTarget(t *testing.T, loginURL, token, expiry string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(loginURL)
	if err != nil {
		t.Error("could not parse the login URL")
		return nil
	}
	query := parsed.Query()
	return &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("127.0.0.1", query.Get("port")),
		Path:   "/callback",
		RawQuery: url.Values{
			"state": {query.Get("state")}, "token": {token}, "expires_at": {expiry},
		}.Encode(),
	}
}

func checkCallback(t *testing.T, method string, callback *url.URL, status int) {
	t.Helper()
	req, err := http.NewRequest(method, callback.String(), nil)
	if err != nil {
		t.Error("could not build callback request")
		return
	}
	client := &http.Client{
		Timeout: time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Error("could not reach callback listener")
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		t.Errorf("expected callback status %d, got %d", status, resp.StatusCode)
	}
	if strings.Contains(string(body), testToken) {
		t.Error("callback response exposed the token")
	}
}

func TestBrowserLoginSavesTokenFromCallback(t *testing.T) {
	parent := filepath.Dir(testHome(t))
	home := filepath.Join(parent, "baton")
	t.Setenv("BATON_HOME", home)
	path := filepath.Join(home, "config.json")
	server := profileServer(t, testToken, singleWorkspaceProfile, nil)
	if _, err := runCLI(t.Context(), Deps{}, "", "config", "set", "server_url", server); err != nil {
		t.Fatal(err)
	}
	expiry := testNow.Add(90 * 24 * time.Hour)
	out, err := runCLI(t.Context(), Deps{
		LoginTimeout: 3 * time.Second,
		OpenBrowser: func(loginURL string) error {
			checkCallback(t, http.MethodGet, callbackTarget(t, loginURL, testToken, expiry.Format(time.RFC3339)), http.StatusOK)
			return nil
		},
	}, "", "login")
	if err != nil || !strings.Contains(out, "ada@example.test") || strings.Contains(out, testToken) {
		t.Fatalf("browser login failed or printed unexpected output: %v", err)
	}
	cfg := readTestConfig(t, path)
	if cfg.Token != testToken || cfg.TokenExpiresAt == nil || !cfg.TokenExpiresAt.Equal(expiry) || cfg.WorkspaceID != workspaceID {
		t.Fatal("config is missing token, expiry, or workspace ID")
	}
	for path, mode := range map[string]os.FileMode{path: 0600, home: 0700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s mode = %o, want %o", path, info.Mode().Perm(), mode)
		}
	}
}

func TestBrowserLoginRejectsWrongState(t *testing.T) {
	path := testHome(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	callbackDone := make(chan struct{})
	out, err := runCLI(ctx, Deps{
		LoginTimeout: time.Second,
		OpenBrowser: func(loginURL string) error {
			defer close(callbackDone)
			callback := callbackTarget(t, loginURL, testToken, "")
			query := callback.Query()
			query.Set("state", strings.Repeat("0", len(query.Get("state"))))
			callback.RawQuery = query.Encode()
			checkCallback(t, http.MethodGet, callback, http.StatusBadRequest)
			cancel()
			return nil
		},
	}, "", "login")
	select {
	case <-callbackDone:
	case <-time.After(2 * time.Second):
		t.Fatal("browser hook did not complete")
	}
	if !errors.Is(err, context.Canceled) || strings.Contains(out, testToken) {
		t.Fatalf("login should wait until canceled, got %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("wrong state did not leave config absent: %v", err)
	}
}

func TestBrowserLoginListensOnLoopbackOnly(t *testing.T) {
	listener, err := newCallbackListener()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address has type %T, want *net.TCPAddr", listener.Addr())
	}
	if !address.IP.Equal(net.ParseIP("127.0.0.1")) || address.IP.IsUnspecified() {
		t.Fatalf("listener IP = %v, want exactly 127.0.0.1", address.IP)
	}
	if address.Port == 0 {
		t.Fatal("listener port = 0, want a non-zero port")
	}
}

func TestBrowserLoginValidatesCallbackRequests(t *testing.T) {
	loginServer(t, testHome(t))
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "CLI"
	}
	_, err = runCLI(t.Context(), Deps{
		LoginTimeout: 3 * time.Second,
		OpenBrowser: func(loginURL string) error {
			callback := callbackTarget(t, loginURL, testToken, "")
			parsed, _ := url.Parse(loginURL)
			query := parsed.Query()
			if len(query) != 3 || len(query.Get("state")) < 32 || query.Get("name") != host {
				t.Error("unexpected login URL parameters")
			}
			checkCallback(t, http.MethodPost, callback, http.StatusMethodNotAllowed)
			wrongPath := *callback
			wrongPath.Path = "/other"
			checkCallback(t, http.MethodGet, &wrongPath, http.StatusNotFound)
			invalid, _ := url.Parse(callback.String())
			params := invalid.Query()
			params.Set("token", "invalid")
			invalid.RawQuery = params.Encode()
			checkCallback(t, http.MethodGet, invalid, http.StatusBadRequest)
			checkCallback(t, http.MethodGet, callback, http.StatusOK)
			return nil
		},
	}, "", "login")
	if err != nil {
		t.Fatal(err)
	}
}

func TestBrowserLoginSucceedsWhenCallbackClientDisconnects(t *testing.T) {
	path := testHome(t)
	verificationStarted := make(chan struct{})
	allowVerification := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("request carried the wrong bearer token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		close(verificationStarted)
		<-allowVerification
		fmt.Fprint(w, singleWorkspaceProfile)
	}))
	defer server.Close()
	if _, err := runCLI(t.Context(), Deps{}, "", "config", "set", "server_url", server.URL); err != nil {
		t.Fatal(err)
	}

	out, err := runCLI(t.Context(), Deps{
		LoginTimeout: 3 * time.Second,
		OpenBrowser: func(loginURL string) error {
			callback := callbackTarget(t, loginURL, testToken, "")
			conn, err := net.DialTimeout("tcp4", callback.Host, time.Second)
			if err != nil {
				return err
			}
			request := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", callback.RequestURI(), callback.Host)
			if _, err := conn.Write([]byte(request)); err != nil {
				conn.Close()
				return err
			}
			if err := conn.Close(); err != nil {
				return err
			}
			<-verificationStarted
			close(allowVerification)
			return nil
		},
	}, "", "login")
	if err != nil || !strings.Contains(out, "ada@example.test") || strings.Contains(out, testToken) {
		t.Fatalf("login after callback disconnect = %q, %v", out, err)
	}
	if cfg := readTestConfig(t, path); cfg.Token != testToken || cfg.WorkspaceID != workspaceID {
		t.Fatal("login after callback disconnect did not save the credential and workspace")
	}
}

func TestBrowserLoginPrintsURL(t *testing.T) {
	loginServer(t, testHome(t))
	out, err := runCLI(t.Context(), Deps{
		LoginTimeout: 3 * time.Second,
		OpenBrowser: func(loginURL string) error {
			checkCallback(t, http.MethodGet, callbackTarget(t, loginURL, testToken, ""), http.StatusOK)
			return nil
		},
	}, "", "login")
	if err != nil || !strings.Contains(out, "/cli-auth?port=") || strings.Contains(out, testToken) {
		t.Fatalf("expected the browser login URL in output, got error %v", err)
	}
}

func TestTokenLoginReadsStdin(t *testing.T) {
	path := testHome(t)
	loginServer(t, path)
	out, err := runCLI(t.Context(), Deps{}, "  "+testToken+" \r\nignored\n", "login", "--token")
	if err != nil || !strings.Contains(out, "ada@example.test") || strings.Contains(out, testToken) {
		t.Fatalf("token login failed or printed unexpected output: %v", err)
	}
	cfg := readTestConfig(t, path)
	if cfg.Token != testToken || cfg.TokenExpiresAt != nil || cfg.WorkspaceID != workspaceID {
		t.Fatal("config is missing the expected token or workspace ID")
	}
}

func TestLoginWithBadTokenSavesNothing(t *testing.T) {
	for _, browser := range []bool{false, true} {
		t.Run(fmt.Sprintf("browser=%t", browser), func(t *testing.T) {
			path := testHome(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/me" || r.Header.Get("Authorization") != "Bearer "+testToken {
					t.Error("unexpected login verification request")
				}
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprintf(w, `{"error":{"code":"unauthorized","message":"Rejected %s"}}`, testToken)
			}))
			defer server.Close()
			target, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			// Route the default server URL to the test API without creating any config.
			transport := http.DefaultTransport
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/api/me" {
					return transport.RoundTrip(req)
				}
				routed := req.Clone(req.Context())
				routed.URL.Host = target.Host
				return transport.RoundTrip(routed)
			})
			t.Cleanup(func() { http.DefaultTransport = transport })
			args := []string{"login", "--token"}
			deps := Deps{}
			if browser {
				args = []string{"login"}
				deps.LoginTimeout = 3 * time.Second
				deps.OpenBrowser = func(loginURL string) error {
					checkCallback(t, http.MethodGet, callbackTarget(t, loginURL, testToken, ""), http.StatusUnauthorized)
					return nil
				}
			}
			out, err := runCLI(t.Context(), deps, testToken+"\n", args...)
			if err == nil || strings.Contains(err.Error(), testToken) || strings.Contains(out, testToken) {
				t.Fatal("rejected login succeeded or exposed the token")
			}
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
				t.Fatalf("expected unauthorized API error, got %v", err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("rejected login left a config: %v", err)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestBrowserLoginTimeoutClosesListener(t *testing.T) {
	path := testHome(t)
	target := make(chan string, 1)
	out, err := runCLI(t.Context(), Deps{
		LoginTimeout: 100 * time.Millisecond,
		OpenBrowser: func(loginURL string) error {
			target <- callbackTarget(t, loginURL, testToken, "").Host
			return errors.New("simulated browser launch failure")
		},
	}, "", "login")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(out, "Open the printed URL") {
		t.Fatalf("expected a timeout and manual browser instructions, got %v", err)
	}

	select {
	case addr := <-target:
		conn, err := net.DialTimeout("tcp4", addr, time.Second)
		if err == nil {
			conn.Close()
			t.Error("callback listener is still accepting connections")
		}
	default:
		t.Error("browser hook did not receive a URL")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("timed-out login left a config: %v", err)
	}
}
