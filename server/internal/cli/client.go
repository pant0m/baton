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

type APIBusyRecipient struct {
	AgentID         string `json:"agent_id"`
	AgentName       string `json:"agent_name"`
	RunID           string `json:"run_id"`
	Status          string `json:"status"`
	Steerable       bool   `json:"steerable"`
	EngineSteerable bool   `json:"engine_steerable"`
}

type APIError struct {
	Status                     int
	Code                       string
	Message                    string
	Field                      string
	Reason                     string
	CurrentRevision            *int32
	CurrentDescriptionRevision *int32
	CurrentDocID               string
	CurrentDocRevision         *int32
	BusyRecipients             []APIBusyRecipient
	Detail                     string
}

func (e *APIError) Error() string {
	message := fmt.Sprintf("API returned HTTP %d", e.Status)
	if e.Code != "" {
		message += " [" + e.Code + "]"
	}
	if e.Field != "" {
		message += " (" + e.Field + ")"
	}
	if e.Message != "" {
		msg := e.Message
		if e.Detail != "" {
			msg = strings.TrimRight(msg, ".")
		}
		message += ": " + msg
	}
	if e.Detail != "" {
		message += "; " + e.Detail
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
		var envelope errorEnvelope
		apiErr := &APIError{Status: resp.StatusCode}
		if err := decodeResponse(resp.Body, &envelope); err != nil {
			apiErr.Message = err.Error()
		} else {
			c.populateAPIError(apiErr, path, envelope)
		}
		return apiErr
	}
	return onSuccess(resp)
}

type errorEnvelope struct {
	Error struct {
		Code       string              `json:"code"`
		Message    string              `json:"message"`
		Field      string              `json:"field"`
		Reason     string              `json:"reason"`
		Current    *apiErrorCurrent    `json:"current"`
		CurrentDoc *apiErrorCurrentDoc `json:"current_doc"`
		Details    *struct {
			BusyRecipients []APIBusyRecipient `json:"busy_recipients"`
		} `json:"details"`
	} `json:"error"`
	Reason     string              `json:"reason"`
	CurrentDoc *apiErrorCurrentDoc `json:"current_doc"`
}

type apiErrorCurrent struct {
	Revision            *int32  `json:"revision"`
	TitleRevision       *int32  `json:"title_revision"`
	DescriptionRevision *int32  `json:"description_revision"`
	Body                *string `json:"body"`
}

type apiErrorCurrentDoc struct {
	ID       string `json:"id"`
	Revision *int32 `json:"revision"`
}

func (c *Client) cleanServerText(value string) string {
	return strings.TrimSpace(c.redact(terminalText(value)))
}

func (c *Client) populateAPIError(apiErr *APIError, reqPath string, env errorEnvelope) {
	apiErr.Code = c.cleanServerText(env.Error.Code)
	apiErr.Message = c.cleanServerText(env.Error.Message)
	apiErr.Field = c.cleanServerText(env.Error.Field)

	reason := env.Error.Reason
	if reason == "" {
		reason = env.Reason
	}
	apiErr.Reason = c.cleanServerText(reason)

	issueRef, pathDocID, isCommentPath := parseErrorTargetFromPath(reqPath)
	issueRef = c.cleanServerText(issueRef)
	pathDocID = c.cleanServerText(pathDocID)

	var parts []string

	if cur := env.Error.Current; cur != nil && cur.Revision != nil {
		apiErr.CurrentRevision = cur.Revision
		apiErr.CurrentDescriptionRevision = cur.DescriptionRevision
		isComment := isCommentPath || (cur.Body != nil && cur.DescriptionRevision == nil && cur.TitleRevision == nil)
		ref := issueRef
		if ref == "" {
			ref = "<issue>"
		}
		if isComment {
			parts = append(parts, fmt.Sprintf(
				"current revision is %d; re-read comments with 'baton issue comment list %s' (or baton_get_issue) and retry with revision %d",
				*cur.Revision, ref, *cur.Revision,
			))
		} else if cur.DescriptionRevision != nil && *cur.DescriptionRevision > 0 {
			parts = append(parts, fmt.Sprintf(
				"current revision is %d (description_revision %d); re-read with 'baton issue get %s' (or baton_get_issue) and retry with --revision %d or --description-revision %d",
				*cur.Revision, *cur.DescriptionRevision, ref, *cur.Revision, *cur.DescriptionRevision,
			))
		} else {
			parts = append(parts, fmt.Sprintf(
				"current revision is %d; re-read with 'baton issue get %s' (or baton_get_issue) and retry with --revision %d",
				*cur.Revision, ref, *cur.Revision,
			))
		}
	}

	doc := env.CurrentDoc
	if doc == nil {
		doc = env.Error.CurrentDoc
	}
	docID := pathDocID
	if doc != nil {
		if cleaned := c.cleanServerText(doc.ID); cleaned != "" {
			docID = cleaned
		}
		apiErr.CurrentDocID = docID
		apiErr.CurrentDocRevision = doc.Revision
	}
	if docID == "" {
		docID = "<doc-id>"
	}

	switch apiErr.Reason {
	case "not_found":
		revText := ""
		if doc != nil && doc.Revision != nil {
			revText = fmt.Sprintf(" in current revision %d", *doc.Revision)
		}
		apiErr.Message = fmt.Sprintf(
			"the quoted text does not occur%s (not_found), so run 'baton doc get %s' or baton_doc_get and copy the exact passage before retrying",
			revText, docID,
		)
	case "ambiguous":
		revText := ""
		if doc != nil && doc.Revision != nil {
			revText = fmt.Sprintf(" in current revision %d", *doc.Revision)
		}
		apiErr.Message = fmt.Sprintf(
			"the quoted text matches multiple places%s (ambiguous), so run 'baton doc get %s' or baton_doc_get and quote more context or pass --replace-all (replace_all: true) before retrying",
			revText, docID,
		)
	default:
		if apiErr.Reason != "" {
			parts = append(parts, "reason: "+apiErr.Reason)
		}
		if doc != nil && doc.Revision != nil {
			parts = append(parts, fmt.Sprintf(
				"current revision is %d; re-read with 'baton doc get %s' (or baton_doc_get) and retry with --expected-revision %d",
				*doc.Revision, docID, *doc.Revision,
			))
		}
	}

	if env.Error.Details != nil && len(env.Error.Details.BusyRecipients) > 0 {
		cleaned := make([]APIBusyRecipient, 0, len(env.Error.Details.BusyRecipients))
		labels := make([]string, 0, len(env.Error.Details.BusyRecipients))
		for _, r := range env.Error.Details.BusyRecipients {
			rec := APIBusyRecipient{
				AgentID:         c.cleanServerText(r.AgentID),
				AgentName:       c.cleanServerText(r.AgentName),
				RunID:           c.cleanServerText(r.RunID),
				Status:          c.cleanServerText(r.Status),
				Steerable:       r.Steerable,
				EngineSteerable: r.EngineSteerable,
			}
			cleaned = append(cleaned, rec)
			name := rec.AgentName
			if name == "" {
				name = rec.AgentID
			}
			labels = append(labels, fmt.Sprintf(
				"%s (agent_id=%s, run_id=%s, status=%s, steerable=%t)",
				name, rec.AgentID, rec.RunID, rec.Status, rec.Steerable,
			))
		}
		apiErr.BusyRecipients = cleaned
		parts = append(parts, fmt.Sprintf(
			"busy recipients: %s; choose an action: steer (when steerable=true), queue, restart, or ignore (pass --steer <agent> / steer_agent_id, set busy_actions, or cancel with 'baton run cancel <run_id>')",
			strings.Join(labels, ", "),
		))
	}

	apiErr.Detail = strings.Join(parts, "; ")
}

func parseErrorTargetFromPath(reqPath string) (issueRef, docID string, isComment bool) {
	clean, _, _ := strings.Cut(strings.TrimLeft(reqPath, "/"), "?")
	segments := strings.Split(clean, "/")
	if len(segments) >= 3 && segments[0] == "api" {
		switch segments[1] {
		case "issues":
			ref, err := url.PathUnescape(segments[2])
			if err != nil {
				ref = segments[2]
			}
			if ref != "batch" && ref != "aggregate" {
				issueRef = ref
			}
			if len(segments) >= 4 && segments[3] == "comments" {
				isComment = true
			}
		case "docs":
			id, err := url.PathUnescape(segments[2])
			if err != nil {
				id = segments[2]
			}
			docID = id
		}
	}
	return issueRef, docID, isComment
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
