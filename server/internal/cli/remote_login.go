package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
)

const (
	defaultRemotePollInterval = 2 * time.Second
	maxRemoteDeviceNameRunes  = 74
)

type cliRemoteCreateRequest struct {
	DeviceName string `json:"device_name"`
}

type cliRemoteCreateResponse struct {
	Code       string    `json:"code"`
	PollSecret string    `json:"poll_secret"`
	ExpiresAt  time.Time `json:"expires_at"`
	ExpiresIn  int       `json:"expires_in"`
}

type cliRemoteExchangeRequest struct {
	Code       string `json:"code"`
	PollSecret string `json:"poll_secret"`
}

type cliRemoteExchangeResponse struct {
	Status    string     `json:"status"`
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expires_at"`
}

func resolveRemoteDeviceName(override string) string {
	raw := strings.TrimSpace(override)
	if raw == "" {
		if host, err := os.Hostname(); err == nil {
			raw = host
		}
	}
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		cleaned = "CLI"
	}
	runes := []rune(cleaned)
	if len(runes) > maxRemoteDeviceNameRunes {
		cleaned = strings.TrimSpace(string(runes[:maxRemoteDeviceNameRunes]))
		if cleaned == "" {
			cleaned = "CLI"
		}
	}
	return cleaned
}

func remoteLogin(cmd *cobra.Command, deps Deps, cfg Config, deviceNameOverride string) (profile, error) {
	app, err := parseBaseURL(cfg.AppURL)
	if err != nil {
		return profile{}, usageErrorf("invalid app_url: %w", err)
	}
	anonCfg := cfg
	anonCfg.Token = ""
	anonCfg.WorkspaceID = ""
	anonClient := NewClient(anonCfg)
	if deps.HTTPClient != nil {
		anonClient.http = deps.HTTPClient
	}

	deviceName := resolveRemoteDeviceName(deviceNameOverride)
	var created cliRemoteCreateResponse
	if err := anonClient.Do(cmd.Context(), http.MethodPost, "/api/auth/cli-remote", cliRemoteCreateRequest{
		DeviceName: deviceName,
	}, &created); err != nil {
		return profile{}, err
	}
	if strings.TrimSpace(created.Code) == "" || strings.TrimSpace(created.PollSecret) == "" {
		return profile{}, errors.New("server returned an incomplete remote login response")
	}

	target := fmt.Sprintf("%s/cli-auth?remote=%s",
		strings.TrimRight(app.String(), "/"),
		url.QueryEscape(created.Code))
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), target); err != nil {
		return profile{}, err
	}
	if _, err := fmt.Fprintf(
		cmd.ErrOrStderr(),
		"Open the URL above in any signed-in browser and confirm code %s to continue.\n",
		terminalText(created.Code),
	); err != nil {
		return profile{}, err
	}

	timeout := deps.LoginTimeout
	serverTTL := time.Duration(created.ExpiresIn) * time.Second
	if timeout <= 0 || (timeout == 5*time.Minute && serverTTL > timeout) {
		if serverTTL > 0 {
			timeout = serverTTL
		} else {
			timeout = 10 * time.Minute
		}
	}
	pollInterval := deps.RemotePollInterval
	if pollInterval <= 0 {
		pollInterval = defaultRemotePollInterval
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
	defer cancel()

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return profile{}, fmt.Errorf("remote login timed out: %w", ctx.Err())
			}
			return profile{}, ctx.Err()
		case <-ticker.C:
			var exchanged cliRemoteExchangeResponse
			err := anonClient.Do(ctx, http.MethodPost, "/api/auth/cli-remote/exchange", cliRemoteExchangeRequest{
				Code:       created.Code,
				PollSecret: created.PollSecret,
			}, &exchanged)
			if err != nil {
				var apiErr *APIError
				if errors.As(err, &apiErr) {
					switch {
					case apiErr.Status == http.StatusTooManyRequests:
						continue
					case apiErr.Status == http.StatusGone && apiErr.Code == "remote_login_cancelled":
						return profile{}, authError("remote login was cancelled")
					case apiErr.Status == http.StatusGone:
						return profile{}, authError("remote login expired or is no longer active")
					}
				}
				return profile{}, err
			}
			switch exchanged.Status {
			case "pending":
				continue
			case "approved":
				if !validToken(exchanged.Token) {
					return profile{}, authError("invalid token format in remote login response")
				}
				return finishLogin(ctx, cfg, loginToken{
					value:     exchanged.Token,
					expiresAt: exchanged.ExpiresAt,
				}, true)
			default:
				return profile{}, fmt.Errorf("unexpected remote login status %q", terminalText(exchanged.Status))
			}
		}
	}
}
