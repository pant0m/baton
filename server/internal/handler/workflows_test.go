package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

const workflowBody = `{"name":"Delivery","description":"For releases","steps":[
	{"status_key":"done","handler":{"type":"none"}},
	{"status_key":"todo","handler":{"type":"none"}},
	{"status_key":"in_review","handler":{"type":"none"}},
	{"status_key":"cancelled","handler":{"type":"none"}}
]}`

const replacementWorkflowBody = `{"name":"Releases","description":"Changed","steps":[
	{"status_key":"done","handler":{"type":"none"}},
	{"status_key":"todo","handler":{"type":"none"}},
	{"status_key":"cancelled","handler":{"type":"none"}}
]}`

func workflowRequest(t *testing.T, client *http.Client, server *testutil.Server, wsID uuid.UUID, csrf, method, suffix, data string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, client, server, wsID, csrf, method, "/api/workflows"+suffix, data)
}

func createWorkflowViaHTTP(t *testing.T, client *http.Client, server *testutil.Server, wsID uuid.UUID, csrf string) string {
	t.Helper()
	resp, body := workflowRequest(t, client, server, wsID, csrf, http.MethodPost, "", workflowBody)
	var data struct{ ID uuid.UUID }
	if err := json.Unmarshal([]byte(body), &data); err != nil || resp.StatusCode != http.StatusCreated || data.ID == uuid.Nil {
		t.Fatalf("create workflow = %d %s", resp.StatusCode, body)
	}
	return "/" + data.ID.String()
}

func TestMemberCannotWriteWorkflows(t *testing.T) {
	server := testutil.NewServer(t)
	owner, ownerCSRF := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, owner, ownerCSRF)
	path := createWorkflowViaHTTP(t, owner, server, wsID, ownerCSRF)
	member, csrf := loginClientForEmail(t, server, "member@x.com")
	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "member@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, server.Pool, wsID, user.ID, "member")
	for _, path := range []string{"", path} {
		resp, body := workflowRequest(t, member, server, wsID, "", http.MethodGet, path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("member GET = %d %s", resp.StatusCode, body)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		suffix := path
		if method == http.MethodPost {
			suffix = ""
		}
		resp, body := workflowRequest(t, member, server, wsID, csrf, method, suffix, workflowBody)
		assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
}

func assertWorkflowKeys(t *testing.T, obj map[string]json.RawMessage, want ...string) {
	t.Helper()
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Errorf("JSON keys = %v, want %v", keys, want)
	}
}

func TestWorkflowResponseShape(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	path := createWorkflowViaHTTP(t, client, server, wsID, csrf)
	resp, body := workflowRequest(t, client, server, wsID, "", http.MethodGet, path, "")
	var workflow map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &workflow); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d %s", resp.StatusCode, body)
	}
	assertWorkflowKeys(t, workflow, "id", "name", "description", "is_default", "created_by", "created_at", "updated_at", "steps")
	var steps []map[string]json.RawMessage
	if err := json.Unmarshal(workflow["steps"], &steps); err != nil || len(steps) != 4 {
		t.Fatalf("steps = %s, %v", workflow["steps"], err)
	}
	for _, step := range steps {
		assertWorkflowKeys(t, step, "status_key", "position", "handler", "instructions", "next_status_key", "back_status_key", "effective_next_status_key")
		if string(step["handler"]) != `{"type":"none","id":null}` {
			t.Errorf("handler = %s", step["handler"])
		}
	}
	if string(steps[0]["effective_next_status_key"]) != `"in_review"` || string(steps[3]["effective_next_status_key"]) != "null" {
		t.Errorf("effective targets = %s", workflow["steps"])
	}
	resp, body = workflowRequest(t, client, server, wsID, "", http.MethodGet, "", "")
	var list map[string][]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &list); err != nil || resp.StatusCode != http.StatusOK ||
		len(list) != 1 || len(list["workflows"]) != 2 || string(list["workflows"][1]["steps"]) != string(workflow["steps"]) {
		t.Fatalf("list = %d %s", resp.StatusCode, body)
	}
}

func TestWorkflowConflicts(t *testing.T) {
	checks := service.WorkflowUsage{
		IssuesOnStep: func(_ context.Context, _ pgx.Tx, _, _ uuid.UUID, key string) (int, error) {
			if key == "in_review" {
				return 3, nil
			}
			return 0, nil
		},
		UsedByProject: func(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (bool, error) {
			return true, nil
		},
	}
	server := testutil.NewServerWithWorkflowUsage(t, checks)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	path := createWorkflowViaHTTP(t, client, server, wsID, csrf)
	resp, body := workflowRequest(t, client, server, wsID, csrf, http.MethodPut, path, replacementWorkflowBody)
	assertStatusError(t, resp, body, http.StatusConflict, "steps_in_use", "")
	var data struct {
		Error struct {
			Statuses []struct {
				Key   string `json:"status_key"`
				Count int    `json:"issue_count"`
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || len(data.Error.Statuses) != 1 ||
		data.Error.Statuses[0].Key != "in_review" || data.Error.Statuses[0].Count != 3 {
		t.Fatalf("steps_in_use body = %s", body)
	}
	resp, body = workflowRequest(t, client, server, wsID, "", http.MethodGet, path, "")
	var unchanged struct {
		Name  string
		Steps []json.RawMessage
	}
	if err := json.Unmarshal([]byte(body), &unchanged); err != nil || resp.StatusCode != http.StatusOK || unchanged.Name != "Delivery" || len(unchanged.Steps) != 4 {
		t.Fatalf("GET after failed update = %d %s", resp.StatusCode, body)
	}
	resp, body = workflowRequest(t, client, server, wsID, csrf, http.MethodDelete, path, "")
	assertStatusError(t, resp, body, http.StatusConflict, "workflow_in_use", "")

	resp, body = workflowRequest(t, client, server, wsID, "", http.MethodGet, "", "")
	var list struct {
		Workflows []struct {
			ID        uuid.UUID
			IsDefault bool `json:"is_default"`
		}
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil || resp.StatusCode != http.StatusOK || len(list.Workflows) != 2 || !list.Workflows[0].IsDefault {
		t.Fatalf("workflow list = %d %s", resp.StatusCode, body)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		resp, body = workflowRequest(t, client, server, wsID, csrf, method, "/"+list.Workflows[0].ID.String(), workflowBody)
		assertStatusError(t, resp, body, http.StatusConflict, "default_workflow", "")
	}
}

func TestWorkflowEndpointsScopeAndReplace(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	path := createWorkflowViaHTTP(t, client, server, wsID, csrf)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces", `{"name":"Other","slug":"other-workspace"}`, csrf)
	var other struct{ ID uuid.UUID }
	if err := json.Unmarshal([]byte(body), &other); err != nil || resp.StatusCode != http.StatusCreated || other.ID == uuid.Nil {
		t.Fatalf("create other workspace = %d %s", resp.StatusCode, body)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		resp, body := workflowRequest(t, client, server, other.ID, csrf, method, path, replacementWorkflowBody)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	admin, adminCSRF := loginClientForEmail(t, server, "workflow-admin@x.com")
	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "workflow-admin@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, server.Pool, wsID, user.ID, "admin")
	server.Clock.Advance(time.Millisecond)
	resp, body = workflowRequest(t, admin, server, wsID, adminCSRF, http.MethodPut, path, replacementWorkflowBody)
	var replacement struct {
		Name, Description string
		UpdatedAt         time.Time `json:"updated_at"`
		Steps             []json.RawMessage
	}
	if err := json.Unmarshal([]byte(body), &replacement); err != nil || resp.StatusCode != http.StatusOK || replacement.Name != "Releases" ||
		replacement.Description != "Changed" || len(replacement.Steps) != 3 || !replacement.UpdatedAt.Equal(server.Clock.Now()) {
		t.Fatalf("PUT = %d %s, want replacement at injected time", resp.StatusCode, body)
	}
	resp, body = workflowRequest(t, admin, server, wsID, adminCSRF, http.MethodDelete, path, "")
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Errorf("DELETE = %d %s", resp.StatusCode, body)
	}
	resp, body = workflowRequest(t, client, server, wsID, "", http.MethodGet, path, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = workflowRequest(t, admin, server, wsID, adminCSRF, http.MethodPost, "", replacementWorkflowBody)
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("re-create deleted name = %d %s, want 201", resp.StatusCode, body)
	}
}

func TestWorkflowUnsupportedHandlerIs400(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	for _, kind := range []string{"agent", "squad"} {
		input := fmt.Sprintf(`{"name":"QA","steps":[{"status_key":"todo","handler":{"type":%q}},{"status_key":"done","handler":{"type":"none"}},{"status_key":"cancelled","handler":{"type":"none"}}]}`, kind)
		resp, body := workflowRequest(t, client, server, wsID, csrf, http.MethodPost, "", input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "not_supported_yet", "")
	}
}

func TestWorkflowAcceptsLongInstructions(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	instructions := strings.Repeat("字", 8000)
	var input struct {
		Name  string
		Steps []struct {
			StatusKey    string         `json:"status_key"`
			Handler      map[string]any `json:"handler"`
			Instructions string         `json:"instructions"`
		}
	}
	if err := json.Unmarshal([]byte(workflowBody), &input); err != nil {
		t.Fatal(err)
	}
	for i := range input.Steps {
		input.Steps[i].Instructions = instructions
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := workflowRequest(t, client, server, wsID, csrf, http.MethodPost, "", string(data))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST with %d bytes = %d %s", len(data), resp.StatusCode, body)
	}
	var out struct {
		Steps []struct{ Instructions string }
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Steps) != len(input.Steps) ||
		out.Steps[0].Instructions != instructions {
		t.Fatalf("long instructions were not returned intact: %v", err)
	}
}

func TestWorkflowMalformedAndOversizedJSON(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	path := createWorkflowViaHTTP(t, client, server, wsID, csrf)
	for method, suffix := range map[string]string{http.MethodPost: "", http.MethodPut: path} {
		for _, input := range []string{"{", `{"name":"` + strings.Repeat("x", 5<<20) + `"}`} {
			resp, body := workflowRequest(t, client, server, wsID, csrf, method, suffix, input)
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "name")
		}
	}
}

func TestWorkflowControlCharacters(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	path := createWorkflowViaHTTP(t, client, server, wsID, csrf)
	for method, suffix := range map[string]string{http.MethodPost: "", http.MethodPut: path} {
		for _, field := range []string{"status_key", "next_status_key", "back_status_key"} {
			for _, invalid := range []string{`todo\u0000`, `todo\u0085`} {
				step := fmt.Sprintf(`"status_key":"todo",%q:"%s",`, field, invalid)
				if field == "status_key" {
					step = fmt.Sprintf(`"status_key":"%s",`, invalid)
				}
				input := strings.Replace(workflowBody, `"status_key":"todo",`, step, 1)
				resp, body := workflowRequest(t, client, server, wsID, csrf, method, suffix, input)
				assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "steps[1]."+field)
				want := fmt.Sprintf(`{"error":{"code":"validation","message":"status keys must not contain control characters","field":%q}}`, "steps[1]."+field)
				if body != want {
					t.Errorf("%s %s with %q: body = %s, want %s", method, field, invalid, body, want)
				}
			}
		}
	}
}

func TestWorkflowHandoffValidationBody(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	other, otherCSRF := loginClientForEmail(t, server, "other-workspace@x.com")
	resp, body := authRequest(t, other, server, http.MethodPost, "/api/workspaces", `{"name":"Other","slug":"handoff-other"}`, otherCSRF)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create other workspace = %d %s", resp.StatusCode, body)
	}
	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "other-workspace@x.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{user.ID, uuid.New()} {
		input := strings.Replace(workflowBody, `"status_key":"todo","handler":{"type":"none"}`,
			fmt.Sprintf(`"status_key":"todo","handler":{"type":"member","id":"%s"}`, id), 1)
		resp, body := workflowRequest(t, client, server, wsID, csrf, http.MethodPost, "", input)
		const want = `{"error":{"code":"validation","message":"handler must be a member of this workspace","field":"steps[1].handler_id"}}`
		if resp.StatusCode != http.StatusBadRequest || body != want {
			t.Errorf("handoff response = %d %s", resp.StatusCode, body)
		}
	}
}

func TestWorkflowOmittedHandlerAndMemberWireShape(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	var owner uuid.UUID
	if err := server.Pool.QueryRow(t.Context(), "SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'", wsID).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	input := fmt.Sprintf(`{"name":"Delivery","steps":[{"status_key":"todo","handler":{"type":"member","id":"%s"}},{"status_key":"done"},{"status_key":"cancelled"}]}`, owner)
	resp, body := workflowRequest(t, client, server, wsID, csrf, http.MethodPost, "", input)
	var out struct {
		ID    uuid.UUID
		Steps []struct{ Handler json.RawMessage }
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || resp.StatusCode != http.StatusCreated || len(out.Steps) != 3 {
		t.Fatalf("create workflow = %d %s", resp.StatusCode, body)
	}
	if got, want := string(out.Steps[0].Handler), fmt.Sprintf(`{"type":"member","id":"%s"}`, owner); got != want {
		t.Errorf("member handler = %s, want %s", got, want)
	}
	if got := string(out.Steps[1].Handler); got != `{"type":"none","id":null}` {
		t.Errorf("omitted handler = %s", got)
	}
	if _, err := server.Pool.Exec(t.Context(), "UPDATE workflows SET created_by = NULL WHERE workspace_id = $1 AND id = $2", wsID, out.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = workflowRequest(t, client, server, wsID, "", http.MethodGet, "/"+out.ID.String(), "")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil || resp.StatusCode != http.StatusOK || string(fields["created_by"]) != "null" {
		t.Fatalf("workflow without recorded creator = %d %s", resp.StatusCode, body)
	}
}

func TestWorkflowKeepsStoredHandlerAfterMemberLeaves(t *testing.T) {
	f := newProjectFixture(t)
	_, member := f.member(t, f.ws, "departed-handler@example.com", "member")
	withMember := func(id uuid.UUID) string {
		return strings.Replace(workflowBody, `"status_key":"in_review","handler":{"type":"none"}`,
			fmt.Sprintf(`"status_key":"in_review","handler":{"type":"member","id":"%s"}`, id), 1)
	}
	resp, body := workflowRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "", withMember(member))
	id := strings.Trim(string(projectFields(t, resp, body, 201)["id"]), `"`)
	if _, err := f.server.Pool.Exec(t.Context(), "DELETE FROM members WHERE workspace_id=$1 AND user_id=$2", f.ws, member); err != nil {
		t.Fatal(err)
	}
	update := func(input string) (*http.Response, string) {
		return workflowRequest(t, f.client, f.server, f.ws, f.csrf, "PUT", "/"+id, input)
	}
	resp, body = update(strings.Replace(withMember(member), "For releases", "Updated", 1))
	if resp.StatusCode != 200 || !strings.Contains(body, member.String()) {
		t.Errorf("edit with unchanged handler = %d %s", resp.StatusCode, body)
	}
	resp, body = update(withMember(uuid.New()))
	assertStatusError(t, resp, body, 400, "validation", "steps[2].handler_id")

	resp, body = update(replacementWorkflowBody)
	projectFields(t, resp, body, 200)
	resp, body = update(withMember(member))
	assertStatusError(t, resp, body, 400, "validation", "steps[2].handler_id")
}

func TestWorkflowRemovedTransitionTargetReportsReferringIndex(t *testing.T) {
	f := newProjectFixture(t)
	path := createWorkflowViaHTTP(t, f.client, f.server, f.ws, f.csrf)
	for _, field := range []string{"next_status_key", "back_status_key"} {
		input := strings.Replace(replacementWorkflowBody, `"status_key":"todo",`,
			fmt.Sprintf(`"status_key":"todo",%q:"in_review",`, field), 1)
		resp, body := workflowRequest(t, f.client, f.server, f.ws, f.csrf, "PUT", path, input)
		assertStatusError(t, resp, body, 400, "validation", "steps[1]."+field)
	}
}

func TestWorkflowRequestIndexesMalformedStepFields(t *testing.T) {
	f := newProjectFixture(t)
	path := createWorkflowViaHTTP(t, f.client, f.server, f.ws, f.csrf)
	for _, tc := range []struct{ field, input string }{
		{"status_key", `{"status_key":42}`},
		{"instructions", `{"status_key":"todo","instructions":42}`},
		{"handler_type", `{"status_key":"todo","handler":{"type":42}}`},
		{"handler_id", `{"status_key":"todo","handler":{"type":"member","id":"not-a-uuid"}}`},
		{"next_status_key", `{"status_key":"todo","next_status_key":[]}`},
		{"back_status_key", `{"status_key":"todo","back_status_key":false}`},
	} {
		body := `{"name":"Workflow","steps":[{"status_key":"done"},` + tc.input + `,{"status_key":"cancelled"}]}`
		for method, suffix := range map[string]string{"POST": "", "PUT": path} {
			resp, text := workflowRequest(t, f.client, f.server, f.ws, f.csrf, method, suffix, body)
			assertStatusError(t, resp, text, 400, "validation", "steps[1]."+tc.field)
		}
	}
}
