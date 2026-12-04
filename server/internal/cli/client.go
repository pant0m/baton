package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"baton/server/pkg/agent"
)

type APIError struct {
	Status  int
	Code    string
	Message string
	Field   string
}

func (e *APIError) Error() string {
	message := fmt.Sprintf("API returned HTTP %d", e.Status)
	if e.Code != "" {
		message += " [" + e.Code + "]"
	}
	if e.Code == "validation" && e.Field != "" {
		message += " (" + e.Field + ")"
	}
	if e.Message != "" {
		message += ": " + e.Message
	}
	return message
}

type Client struct {
	cfg          Config
	http         *http.Client
	redactor     *agent.Redactor
	unauthorized error
}

func NewClient(cfg Config) *Client {
	return &Client{cfg: cfg, redactor: agent.NewRedactor(cfg.Token), http: &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func parseBaseURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || agent.ContainsBatonToken(value) {
		return nil, errors.New("expected an HTTP or HTTPS base URL without credentials, query, or fragment")
	}
	return u, nil
}

func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	return c.do(ctx, method, path, body, out, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any, headers *http.Header) error {
	var payload []byte
	var contentType string
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return errors.New("encode API request")
		}
		contentType = "application/json"
	}
	return c.send(ctx, method, path, bytes.NewReader(payload), contentType, out, headers)
}

func (c *Client) runAuthenticated() bool {
	return strings.HasPrefix(c.cfg.Token, "bat_run_")
}

func (c *Client) send(ctx context.Context, method, path string, body io.Reader, contentType string, out any, headers *http.Header) error {
	return c.request(ctx, method, path, body, contentType, func(resp *http.Response) error {
		if out != nil {
			if err := decodeResponse(resp.Body, out); err != nil {
				return err
			}
		}
		if headers != nil {
			*headers = resp.Header
		}
		return nil
	})
}

func (c *Client) request(ctx context.Context, method, path string, body io.Reader, contentType string, onSuccess func(*http.Response) error) error {
	base, err := parseBaseURL(c.cfg.ServerURL)
	if err != nil {
		return usageErrorf("invalid server_url: %w", err)
	}
	endpoint := strings.TrimRight(base.String(), "/") + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errors.New("build API request")
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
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
		return fmt.Errorf("send API request: %s", c.redact(terminalText(err.Error())))
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized && c.unauthorized != nil {
		return c.unauthorized
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Field   string `json:"field"`
			} `json:"error"`
		}
		apiErr := &APIError{Status: resp.StatusCode}
		if err := decodeResponse(resp.Body, &envelope); err != nil {
			apiErr.Message = err.Error()
		} else {
			apiErr.Code = c.redact(terminalText(envelope.Error.Code))
			apiErr.Message = c.redact(terminalText(envelope.Error.Message))
			apiErr.Field = c.redact(terminalText(envelope.Error.Field))
		}
		return apiErr
	}
	return onSuccess(resp)
}

func decodeResponse(body io.Reader, out any) error {
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(out); err != nil {
		return errors.New("invalid JSON response from the API")
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return errors.New("invalid JSON response from the API")
	}
	return nil
}

// redact removes the client's token and any other Baton token.
func (c *Client) redact(value string) string {
	if c.redactor == nil {
		c.redactor = agent.NewRedactor(c.cfg.Token)
	}
	return c.redactor.RedactString(value)
}

type profile struct {
	User struct {
		ID       string  `json:"id"`
		Name     string  `json:"name"`
		Email    string  `json:"email"`
		Timezone *string `json:"timezone"`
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
