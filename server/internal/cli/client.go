package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("API returned HTTP %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("API returned HTTP %d", e.Status)
}

type Client struct {
	cfg  Config
	http *http.Client
}

func NewClient(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func parseBaseURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || tokenPattern.MatchString(value) {
		return nil, errors.New("expected an HTTP or HTTPS base URL without credentials, query, or fragment")
	}
	return u, nil
}

func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	base, err := parseBaseURL(c.cfg.ServerURL)
	if err != nil {
		return fmt.Errorf("invalid server_url: %w", err)
	}
	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return errors.New("encode API request")
		}
	}
	endpoint := strings.TrimRight(base.String(), "/") + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("build API request")
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}
	if c.cfg.WorkspaceID != "" {
		req.Header.Set("X-Workspace-ID", c.cfg.WorkspaceID)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("send API request: %w", err)
		}
		return fmt.Errorf("send API request: %s", c.redact(err.Error()))
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		apiErr := &APIError{Status: resp.StatusCode}
		if json.NewDecoder(resp.Body).Decode(&envelope) == nil {
			apiErr.Code = c.redact(envelope.Error.Code)
			apiErr.Message = c.redact(envelope.Error.Message)
		}
		return apiErr
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return errors.New("decode API response")
		}
	}
	return nil
}

func (c *Client) redact(value string) string {
	if c.cfg.Token != "" {
		value = strings.ReplaceAll(value, c.cfg.Token, "[redacted]")
	}
	return tokenPattern.ReplaceAllString(value, "[redacted]")
}

type profile struct {
	User struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
	Workspaces []workspace `json:"workspaces"`
}

type workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func (c *Client) me(ctx context.Context) (profile, error) {
	var me profile
	err := c.Do(ctx, http.MethodGet, "/api/me", nil, &me)
	return me, err
}
