package daemon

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
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

type Client struct {
	base            *url.URL
	pat, workspace  string
	secrets         []string
	http, claimHTTP *http.Client
	redactor        *agent.Redactor
}

type apiError struct {
	status             int
	code, message      string
	expectedGeneration *int64
}

func (e *apiError) Error() string {
	return fmt.Sprintf("daemon API returned HTTP %d (%s): %s", e.status, e.code, e.message)
}

func (e *apiError) permanent() bool {
	return e.status < 500 && e.status != http.StatusTooManyRequests && e.status != http.StatusRequestTimeout
}

func terminalRuntimeError(err error) bool {
	var serverErr *apiError
	return errors.As(err, &serverErr) &&
		(serverErr.code == "stale_generation" || serverErr.status == http.StatusUnauthorized || serverErr.status == http.StatusForbidden)
}

func newClient(cfg Config, secret string) (*Client, error) {
	base, err := url.Parse(cfg.APIURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") ||
		base.Hostname() == "" || base.User != nil || base.ForceQuery || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("daemon API URL must be an HTTP or HTTPS base URL")
	}
	control := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	claim := *control
	claim.Timeout = 60 * time.Second
	return &Client{base: base, pat: cfg.PAT, workspace: cfg.WorkspaceID,
		secrets:  []string{cfg.PAT, secret},
		redactor: agent.NewRedactor(cfg.PAT, secret), http: control, claimHTTP: &claim}, nil
}

func (c *Client) headers() http.Header {
	h := make(http.Header)
	h.Set("Authorization", "Bearer "+c.pat)
	if c.workspace != "" {
		h.Set("X-Workspace-ID", c.workspace)
	}
	return h
}

func (c *Client) responseError(resp *http.Response) error {
	var payload struct {
		ExpectedGeneration *int64 `json:"expected_generation"`
		Error              struct {
			Code               string `json:"code"`
			Message            string `json:"message"`
			ExpectedGeneration *int64 `json:"expected_generation"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload)
	expected := payload.Error.ExpectedGeneration
	if expected == nil {
		expected = payload.ExpectedGeneration
	}
	return &apiError{status: resp.StatusCode, code: c.redactor.RedactString(payload.Error.Code),
		message: c.redactor.RedactString(payload.Error.Message), expectedGeneration: expected}
}

func (c *Client) do(ctx context.Context, method, route string, body, out any, status int) (int, error) {
	var raw []byte
	if body != nil {
		var err error
		raw, err = encodeJSON(body)
		if err != nil {
			return 0, errors.New("encode daemon API request")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.base.String(), "/")+route, bytes.NewReader(raw))
	if err != nil {
		return 0, errors.New("build daemon API request")
	}
	req.Header = c.headers()
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	claim := method == http.MethodPost && route == "/api/daemon/runs/claim"
	resolveSkills := method == http.MethodPost && strings.HasSuffix(route, "/skills/resolve")
	client := c.http
	if claim || resolveSkills {
		client = c.claimHTTP
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("send daemon API request: %s", c.redactor.RedactString(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent && claim {
		return resp.StatusCode, nil
	}
	if resp.StatusCode != status {
		return resp.StatusCode, c.responseError(resp)
	}
	if out != nil {
		limit := int64(32 << 20)
		if claim || resolveSkills {
			limit = protocol.MaxClaimBundleBytes
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out); err != nil {
			return resp.StatusCode, errors.New("invalid JSON from daemon API")
		}
	}
	return resp.StatusCode, nil
}

type MeWorkspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func (c *Client) ListWorkspaces(ctx context.Context) ([]MeWorkspace, error) {
	var out struct {
		Workspaces []MeWorkspace `json:"workspaces"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/api/me", nil, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return out.Workspaces, nil
}

func (c *Client) Register(ctx context.Context, in protocol.RegisterRequest) (out protocol.RegisterResponse, err error) {
	_, err = c.do(ctx, http.MethodPost, "/api/daemon/register", in, &out, http.StatusOK)
	return
}

func daemonCapabilities() []string {
	return []string{
		protocol.DaemonCapabilitySkillBundlesV1,
		protocol.DaemonCapabilityPlatformSkillV1,
	}
}

func (c *Client) Claim(ctx context.Context, runtimeID uuid.UUID, generation int64) (*protocol.RunExecutionBundle, error) {
	var out protocol.RunExecutionBundle
	status, err := c.do(ctx, http.MethodPost, "/api/daemon/runs/claim",
		protocol.ClaimRequest{RuntimeID: runtimeID, Generation: generation, Capabilities: daemonCapabilities()}, &out, http.StatusOK)
	if err != nil || status == http.StatusNoContent {
		return nil, err
	}
	if out.Run.ID == uuid.Nil {
		return nil, errors.New("claim response omitted the run ID")
	}
	return &out, nil
}

func (c *Client) ResolveRunSkills(ctx context.Context, runID uuid.UUID, in protocol.ResolveRunSkillsRequest) (out protocol.ResolveRunSkillsResponse, err error) {
	_, err = c.do(ctx, http.MethodPost, runRoute(runID, "skills/resolve"), in, &out, http.StatusOK)
	return
}

// StartRun marks a claimed run running. contextAck reports how the run was prepared and is
// sent only with the first start; a later steerable upgrade passes nil.
func (c *Client) StartRun(ctx context.Context, runID, runtimeID uuid.UUID, generation int64, steerable bool, contextAck *protocol.RunContextAck) (out protocol.StartRunResponse, err error) {
	_, err = c.do(ctx, http.MethodPost, runRoute(runID, "start"),
		protocol.StartRunRequest{RuntimeID: runtimeID, Generation: generation, Steerable: steerable, ContextAck: contextAck}, &out, http.StatusOK)
	return
}

func (c *Client) HeartbeatRun(ctx context.Context, runID, runtimeID uuid.UUID, generation int64) (out protocol.RunHeartbeatResponse, err error) {
	_, err = c.do(ctx, http.MethodPost, runRoute(runID, "heartbeat"),
		protocol.RunHeartbeatRequest{RuntimeID: runtimeID, Generation: generation}, &out, http.StatusOK)
	return
}

func (c *Client) AckRunInput(ctx context.Context, runID, inputID uuid.UUID, in protocol.AckRunInputRequest) (out protocol.AckRunInputResponse, err error) {
	_, err = c.do(ctx, http.MethodPost, runRoute(runID, "inputs/"+inputID.String()+"/ack"), in, &out, http.StatusOK)
	return
}

func (c *Client) PostEvents(ctx context.Context, runID uuid.UUID, in protocol.EventsBatchRequest) (out protocol.EventsBatchResponse, err error) {
	_, err = c.do(ctx, http.MethodPost, runRoute(runID, "events"), in, &out, http.StatusOK)
	return
}

func (c *Client) PostUsage(ctx context.Context, runID uuid.UUID, in protocol.UsageReportRequest) error {
	_, err := c.do(ctx, http.MethodPost, runRoute(runID, "usage"), in, nil, http.StatusNoContent)
	return err
}

func (c *Client) PutSession(ctx context.Context, runID uuid.UUID, in protocol.SessionUpdateRequest) error {
	_, err := c.do(ctx, http.MethodPut, runRoute(runID, "session"), in, nil, http.StatusNoContent)
	return err
}

func (c *Client) FinishRun(ctx context.Context, runID uuid.UUID, in protocol.FinishRunRequest) (out protocol.FinishRunResponse, err error) {
	_, err = c.do(ctx, http.MethodPost, runRoute(runID, "finish"), in, &out, http.StatusOK)
	return
}

// ReportDirectoryWait reports whether a run is waiting for a directory lock
// another run holds.
func (c *Client) ReportDirectoryWait(ctx context.Context, runID uuid.UUID, in protocol.DirectoryWaitRequest) error {
	_, err := c.do(ctx, http.MethodPut, runRoute(runID, "directory-wait"), in, nil, http.StatusNoContent)
	return err
}

func (c *Client) ResolveRuntimeProfiles(ctx context.Context, in protocol.ResolveDaemonRuntimeProfilesRequest) ([]protocol.DaemonRuntimeProfile, error) {
	var out protocol.ResolveDaemonRuntimeProfilesResponse
	if _, err := c.do(ctx, http.MethodPost, "/api/daemon/runtime-profiles", in, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return out.Profiles, nil
}

func (c *Client) ReportIssueEnvironment(ctx context.Context, issueID uuid.UUID, in protocol.ReportIssueEnvironmentRequest) error {
	var out map[string]any
	_, err := c.do(ctx, http.MethodPost, "/api/daemon/issues/"+issueID.String()+"/environments/report", in, &out, http.StatusOK)
	return err
}

func runRoute(runID uuid.UUID, action string) string {
	return "/api/daemon/runs/" + runID.String() + "/" + action
}

// This listing provides the CAS value on servers that omit it from stale-generation errors.
func (c *Client) currentGeneration(ctx context.Context, machineID, kind string) (int64, error) {
	var out protocol.RegisterResponse
	if _, err := c.do(ctx, http.MethodGet, "/api/runtimes", nil, &out, http.StatusOK); err != nil {
		return 0, err
	}
	var generation int64
	for _, rt := range out.Runtimes {
		if rt.MachineID == machineID && (kind == "" || rt.CLIKind == kind) {
			generation = max(generation, rt.Generation)
		}
	}
	return generation, nil
}
