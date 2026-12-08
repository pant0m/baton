package handler_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
)

func runtimeDeleteRequest(t *testing.T, f projectFixture, id string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, "/api/runtimes/"+id, "")
}

func TestDeleteRuntimeEndpoint(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "runtime-member@x.com", "member")
	admin, _ := f.member(t, f.ws, "runtime-admin@x.com", "admin")
	owner := ownerID(t, f)
	pool := f.server.Pool
	now := f.server.Clock.Now()

	offline := testutil.InsertRuntime(t, pool, f.ws, owner, now.Add(-2*time.Hour))
	active := testutil.InsertAgent(t, pool, f.ws, owner, offline, "Bound", false)
	archived := testutil.InsertAgent(t, pool, f.ws, owner, offline, "Old bound", true)
	historical := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: active, RuntimeID: offline, Status: "completed", CreatedAt: now})

	resp, body := runtimeDeleteRequest(t, member, offline.String())
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		resp, body = runtimeDeleteRequest(t, admin, id)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	other := f
	other.ws = f.otherWorkspace(t)
	resp, body = runtimeDeleteRequest(t, other, offline.String())
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	online := testutil.InsertRuntime(t, pool, f.ws, owner, now)
	resp, body = runtimeDeleteRequest(t, f, online.String())
	assertStatusError(t, resp, body, http.StatusConflict, "runtime_online", "")

	busy := testutil.InsertRuntime(t, pool, f.ws, owner, now.Add(-2*time.Hour))
	testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, RuntimeID: busy, Status: "running", CreatedAt: now})
	resp, body = runtimeDeleteRequest(t, admin, busy.String())
	assertStatusError(t, resp, body, http.StatusConflict, "runtime_in_use", "")

	resp, body = runtimeDeleteRequest(t, admin, offline.String())
	fields := projectFields(t, resp, body, http.StatusOK)
	assertWorkflowKeys(t, fields, "deleted_runtime_id", "unbound_agent_ids")
	var deleted uuid.UUID
	var unbound []uuid.UUID
	if json.Unmarshal(fields["deleted_runtime_id"], &deleted) != nil || json.Unmarshal(fields["unbound_agent_ids"], &unbound) != nil || deleted != offline {
		t.Fatalf("delete response = %s", body)
	}
	slices.SortFunc(unbound, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	want := []uuid.UUID{active, archived}
	slices.SortFunc(want, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if !slices.Equal(unbound, want) {
		t.Fatalf("unbound = %v, want %v", unbound, want)
	}
	var bound int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM agents WHERE workspace_id = $1 AND runtime_id = $2", f.ws, offline).Scan(&bound); err != nil || bound != 0 {
		t.Fatalf("agents still bound: %d %v", bound, err)
	}
	var status string
	if err := pool.QueryRow(t.Context(), "SELECT status FROM runs WHERE id = $1 AND runtime_id IS NULL", historical).Scan(&status); err != nil || status != "completed" {
		t.Fatalf("historical run = %q %v", status, err)
	}
	resp, body = runtimeDeleteRequest(t, f, offline.String())
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	bare := testutil.InsertRuntime(t, pool, f.ws, owner, now.Add(-2*time.Hour))
	resp, body = runtimeDeleteRequest(t, f, bare.String())
	fields = projectFields(t, resp, body, http.StatusOK)
	if string(fields["unbound_agent_ids"]) != "[]" {
		t.Fatalf("bare delete = %s", body)
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodGet, "/api/runtimes", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, online.String()) ||
		strings.Contains(body, offline.String()) || strings.Contains(body, bare.String()) {
		t.Fatalf("runtime list after delete = %s", body)
	}
}
