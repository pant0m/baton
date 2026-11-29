package cli

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
)

func openBrowser(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Run()
	case "linux":
		return exec.Command("xdg-open", target).Run()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Run()
	default:
		return errors.New("browser launch is unavailable on this platform")
	}
}

type callbackResult struct {
	me  profile
	err error
}

func newCallbackListener() (net.Listener, error) {
	return (&net.ListenConfig{}).Listen(context.Background(), "tcp4", "127.0.0.1:0")
}

func browserLogin(cmd *cobra.Command, deps Deps, cfg Config) (profile, error) {
	app, err := parseBaseURL(cfg.AppURL)
	if err != nil {
		return profile{}, usageErrorf("invalid app_url: %w", err)
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return profile{}, fmt.Errorf("generate login state: %w", err)
	}
	state := hex.EncodeToString(nonce[:])
	ctx, cancel := context.WithTimeout(cmd.Context(), deps.LoginTimeout)
	defer cancel()

	listener, err := newCallbackListener()
	if err != nil {
		return profile{}, fmt.Errorf("start login callback listener: %w", err)
	}
	defer listener.Close()
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "CLI"
	}
	port := listener.Addr().(*net.TCPAddr).Port
	target := fmt.Sprintf("%s/cli-auth?port=%d&state=%s&name=%s",
		strings.TrimRight(app.String(), "/"), port, state, url.QueryEscape(host))

	results := make(chan callbackResult, 1)
	srv := &http.Server{
		Handler:           loginCallback(ctx, state, cfg, results),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
	}
	defer srv.Close()
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- srv.Serve(listener) }()

	if _, err := fmt.Fprintln(cmd.OutOrStdout(), target); err != nil {
		return profile{}, err
	}
	opened := make(chan error, 1)
	go func() { opened <- deps.OpenBrowser(target) }()

	for {
		select {
		case err := <-opened:
			opened = nil
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "Open the printed URL in your browser to continue.")
			}
		case result := <-results:
			shutdownCtx, stop := context.WithTimeout(context.Background(), time.Second)
			// Give the browser time to receive the response before the deferred close.
			_ = srv.Shutdown(shutdownCtx)
			stop()
			return result.me, result.err
		case err := <-serverErrors:
			return profile{}, fmt.Errorf("serve login callback: %w", err)
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return profile{}, fmt.Errorf("browser login timed out: %w", ctx.Err())
			}
			return profile{}, ctx.Err()
		}
	}
}

func loginCallback(ctx context.Context, state string, cfg Config, results chan<- callbackResult) http.Handler {
	var claimed atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid login state", http.StatusBadRequest)
			return
		}
		credential := loginToken{value: query.Get("token")}
		if !validToken(credential.value) {
			http.Error(w, "Invalid token format", http.StatusBadRequest)
			return
		}
		if value := query.Get("expires_at"); value != "" && value != "null" {
			expiry, err := time.Parse(time.RFC3339, value)
			if err != nil {
				http.Error(w, "Invalid token expiry", http.StatusBadRequest)
				return
			}
			credential.expiresAt = &expiry
		}
		if !claimed.CompareAndSwap(false, true) {
			http.Error(w, "Login callback already received", http.StatusConflict)
			return
		}

		me, err := finishLogin(ctx, cfg, credential, true)
		if err != nil {
			status := http.StatusInternalServerError
			var apiErr *APIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
				status = http.StatusUnauthorized
			}
			http.Error(w, "Login failed. See the terminal for details.", status)
		} else {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprintln(w, "You can close this page.")
		}
		results <- callbackResult{me: me, err: err}
	})
}
