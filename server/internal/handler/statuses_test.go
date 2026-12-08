package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func createStatusWorkspace(t *testing.T, server *testutil.Server, client *http.Client, csrf string) uuid.UUID {
	t.Helper()
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces", createWorkspaceJSON, csrf)
	var created struct{ ID uuid.UUID }
	if err := json.Unmarshal([]byte(body), &created); err != nil ||
		resp.StatusCode != http.StatusCreated || created.ID == uuid.Nil {
		t.Fatalf("create workspace = %d %s, want workspace ID", resp.StatusCode, body)
	}
	return created.ID
}

func statusRequest(t *testing.T, client *http.Client, server *testutil.Server, wsID uuid.UUID, csrf, method, suffix, data string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, client, server, wsID, csrf, method, "/api/statuses"+suffix, data)
}

func workspaceResourceRequest(t *testing.T, client *http.Client, server *testutil.Server, wsID uuid.UUID, csrf, method, path, data string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Workspace-ID", wsID.String())
	return performAuthRequest(t, client, req, csrf)
}

func assertStatusError(t *testing.T, resp *http.Response, body string, wantStatus int, code, field string) {
	t.Helper()
	var data struct {
		Error struct{ Code, Field string }
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || resp.StatusCode != wantStatus ||
		data.Error.Code != code || data.Error.Field != field {
		t.Errorf("response = %d %s, want %d %s with field %q", resp.StatusCode, body, wantStatus, code, field)
	}
}

func TestMemberCannotWriteStatuses(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	owner, ownerCSRF := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, owner, ownerCSRF)
	member, csrf := loginClientForEmail(t, server, "member@x.com")
	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "member@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, server.Pool, wsID, user.ID, "member")
	resp, body := statusRequest(t, member, server, wsID, "", http.MethodGet, "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("member GET = %d %s, want 200", resp.StatusCode, body)
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "", `{"name":"QA","category":"started"}`},
		{http.MethodPatch, "/todo", `{"name":"New name"}`},
		{http.MethodPut, "/order", `{"category":"unstarted","keys":["backlog","todo"]}`},
		{http.MethodDelete, "/todo", ""},
	} {
		t.Run(tc.method, func(t *testing.T) {
			resp, body := statusRequest(t, member, server, wsID, csrf, tc.method, tc.path, tc.body)
			assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
		})
	}
}

func TestStatusEndpointsShapes(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	resp, body := statusRequest(t, client, server, wsID, csrf, http.MethodPost, "", `{"name":"QA","category":"started","color":"#aabbcc"}`)
	const created = `{"key":"qa","name":"QA","category":"started","color":"#AABBCC","position":3,"is_builtin":false}`
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusCreated, created)

	resp, body = statusRequest(t, client, server, wsID, "", http.MethodGet, "", "")
	var list struct{ Statuses []json.RawMessage }
	if err := json.Unmarshal([]byte(body), &list); err != nil ||
		resp.StatusCode != http.StatusOK || len(list.Statuses) != 8 || string(list.Statuses[5]) != created {
		t.Fatalf("GET = %d %s, want seven built-ins and %s", resp.StatusCode, body, created)
	}

	const backlog = `{"key":"backlog","name":"Backlog","category":"unstarted","color":"#64748B","position":0,"is_builtin":true}`
	if string(list.Statuses[0]) != backlog {
		t.Errorf("GET first status = %s, want %s", list.Statuses[0], backlog)
	}
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		resp, body := statusRequest(t, client, server, wsID, csrf, method, "/unknown", `{"name":"QA"}`)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}

	resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodPatch, "/qa", `{"name":"Changed","color":"red"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "color")
	resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodPatch, "/qa", `{"color":"#112233"}`)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, strings.Replace(created, "#AABBCC", "#112233", 1))
	resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodPatch, "/qa", `{"name":"QA Review","color":"#abcdef"}`)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK,
		`{"key":"qa","name":"QA Review","category":"started","color":"#ABCDEF","position":3,"is_builtin":false}`)

	resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodPut, "/order", `{"category":"started","keys":["qa","in_progress","in_review","blocked"]}`)
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("PUT = %d %s, want empty 204", resp.StatusCode, body)
	}
	resp, body = statusRequest(t, client, server, wsID, "", http.MethodGet, "", "")
	const reordered = `{"key":"qa","name":"QA Review","category":"started","color":"#ABCDEF","position":0,"is_builtin":false}`
	if err := json.Unmarshal([]byte(body), &list); err != nil ||
		resp.StatusCode != http.StatusOK || len(list.Statuses) != 8 || string(list.Statuses[2]) != reordered {
		t.Fatalf("GET after reorder = %d %s, want %s first in started", resp.StatusCode, body, reordered)
	}

	resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodDelete, "/qa", "")
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Errorf("DELETE = %d %s, want empty 204", resp.StatusCode, body)
	}
	resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodPatch, "/todo", `{"name":"New name"}`)
	assertStatusError(t, resp, body, http.StatusConflict, "builtin_status", "")
	resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodDelete, "/todo", "")
	assertStatusError(t, resp, body, http.StatusConflict, "builtin_status", "")
}

func TestInvalidColorAndCategoryAre400(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, client, csrf)
	for _, tc := range []struct{ field, body string }{
		{"color", `{"name":"QA","category":"started","color":"red"}`},
		{"color", `{"name":"QA","category":"started","color":"#zzzzzz"}`},
		{"color", `{"name":"QA","category":"started","color":""}`},
		{"category", `{"name":"QA","category":"unknown"}`},
	} {
		resp, body := statusRequest(t, client, server, wsID, csrf, http.MethodPost, "", tc.body)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
}

func TestArchiveStatusInUseIs409(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"issues", "workflows"} {
		t.Run(source, func(t *testing.T) {
			inUse := func(_ context.Context, _ pgx.Tx, _ uuid.UUID, key string) (bool, error) {
				return key == "qa", nil
			}
			usage := service.StatusUsage{}
			if source == "issues" {
				usage.Issues = inUse
			} else {
				usage.Workflows = inUse
			}
			server := testutil.NewServerWithStatusUsage(t, usage)
			client, csrf := loginClient(t, server)
			wsID := createStatusWorkspace(t, server, client, csrf)
			resp, body := statusRequest(t, client, server, wsID, csrf, http.MethodPost, "", `{"name":"QA","category":"started"}`)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("POST = %d %s, want 201", resp.StatusCode, body)
			}
			resp, body = statusRequest(t, client, server, wsID, csrf, http.MethodDelete, "/qa", "")
			assertStatusError(t, resp, body, http.StatusConflict, "status_in_use", "")
			resp, body = statusRequest(t, client, server, wsID, "", http.MethodGet, "", "")
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"key":"qa"`) {
				t.Errorf("GET after rejected archive = %d %s, want active qa", resp.StatusCode, body)
			}
		})
	}
}

func TestAdminCanWriteStatuses(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	owner, ownerCSRF := loginClient(t, server)
	wsID := createStatusWorkspace(t, server, owner, ownerCSRF)
	admin, csrf := loginClientForEmail(t, server, "admin@x.com")
	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "admin@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, server.Pool, wsID, user.ID, "admin")
	resp, body := statusRequest(t, admin, server, wsID, csrf, http.MethodPost, "", `{"name":"QA","category":"started"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("admin POST = %d %s, want 201", resp.StatusCode, body)
	}
}
