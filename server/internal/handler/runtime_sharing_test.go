package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func runtimeRequest(t *testing.T, f projectFixture, method, path, data string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, data)
}

// machineRuntimes lists the runtimes on machine that viewer receives from GET /api/runtimes.
func machineRuntimes(t *testing.T, viewer projectFixture, machine string) []service.Runtime {
	t.Helper()
	resp, body := runtimeRequest(t, viewer, http.MethodGet, "/api/runtimes", "")
	var list service.RegisterRuntimesResult
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &list) != nil {
		t.Fatalf("list runtimes = %d %s", resp.StatusCode, body)
	}
	return slices.DeleteFunc(list.Runtimes, func(rt service.Runtime) bool { return rt.MachineID != machine })
}

func TestRuntimeSharingEndpoints(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	machineOwner, ownerID := f.member(t, f.ws, "machine-owner@x.com", "member")
	teammate, teammateID := f.member(t, f.ws, "machine-teammate@x.com", "member")
	outsider, _ := f.member(t, f.ws, "machine-outsider@x.com", "member")
	admin, _ := f.member(t, f.ws, "machine-admin@x.com", "admin")
	token := createAccessToken(t, f.server, machineOwner.client, machineOwner.csrf, tokenPayload).Token
	resp, body := daemonRequest(t, machineOwner, token, "/api/daemon/register", protocol.RegisterRequest{
		MachineID: "member-laptop", MachineName: "Laptop", BootID: uuid.New(), DaemonSecret: "member-daemon-secret",
		Runtimes: []protocol.RegisterRuntimeSpec{{CLIKind: "claude", MaxConcurrency: 2}, {CLIKind: "codex", MaxConcurrency: 2}},
	})
	var registered service.RegisterRuntimesResult
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &registered) != nil || len(registered.Runtimes) != 2 {
		t.Fatalf("register member machine = %d %s", resp.StatusCode, body)
	}
	runtimeID := registered.Runtimes[0].ID.String()
	sharingPath := "/api/runtimes/" + runtimeID + "/sharing"

	for _, viewer := range []projectFixture{teammate, outsider} {
		rows := machineRuntimes(t, viewer, "member-laptop")
		if len(rows) != 2 || rows[0].SharingMode != "workspace" || rows[0].SharedUserIDs == nil || rows[0].ReportedMachineName != "Laptop" {
			t.Fatalf("default runtime list = %+v", rows)
		}
	}

	resp, body = runtimeRequest(t, teammate, http.MethodPut, sharingPath, `{"sharing_mode":"private"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	for _, tc := range []struct{ input, field string }{
		{`{"sharing_mode":"team"}`, "sharing_mode"},
		{fmt.Sprintf(`{"sharing_mode":"private","shared_user_ids":[%q]}`, teammateID), "shared_user_ids"},
		{fmt.Sprintf(`{"sharing_mode":"members","shared_user_ids":[%q]}`, uuid.New()), "shared_user_ids"},
		{`{"sharing_mode":"members","shared_user_ids":["not-a-uuid"]}`, ""},
		{`{"sharing_mode":"private","note":"unknown"}`, ""},
	} {
		resp, body = runtimeRequest(t, machineOwner, http.MethodPut, sharingPath, tc.input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	resp, body = runtimeRequest(t, machineOwner, http.MethodPut, "/api/runtimes/"+uuid.NewString()+"/sharing", `{"sharing_mode":"private"}`)
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	socket := openRealtime(t, admin)
	resp, body = runtimeRequest(t, machineOwner, http.MethodPut, sharingPath, fmt.Sprintf(`{"sharing_mode":"members","shared_user_ids":[%q,%q]}`, teammateID, ownerID))
	var shared service.RegisterRuntimesResult
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &shared) != nil || len(shared.Runtimes) != 2 {
		t.Fatalf("share machine = %d %s", resp.StatusCode, body)
	}
	for _, rt := range shared.Runtimes {
		if rt.SharingMode != "members" || !slices.Equal(rt.SharedUserIDs, []uuid.UUID{teammateID}) {
			t.Fatalf("shared runtime = %+v", rt)
		}
	}
	expectRealtime(t, socket, f.ws, service.EventRuntimeChanged, service.EventRuntimeChanged)

	if rows := machineRuntimes(t, outsider, "member-laptop"); len(rows) != 0 {
		t.Fatalf("unlisted member sees %+v", rows)
	}
	if rows := machineRuntimes(t, teammate, "member-laptop"); len(rows) != 2 || len(rows[0].SharedUserIDs) != 0 {
		t.Fatalf("listed member sees %+v", rows)
	}
	if rows := machineRuntimes(t, admin, "member-laptop"); len(rows) != 2 || !slices.Equal(rows[0].SharedUserIDs, []uuid.UUID{teammateID}) {
		t.Fatalf("admin sees %+v", rows)
	}

	// Interactive RPCs check sharing before the daemon; this daemon has no connection, so allowed calls end offline.
	browse := "/api/runtimes/" + runtimeID + "/browse-dirs"
	resp, body = runtimeRequest(t, outsider, http.MethodPost, browse, `{"path":""}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "runtime_not_shared", "")
	resp, body = runtimeRequest(t, outsider, http.MethodGet, "/api/runtimes/"+runtimeID+"/providers", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "runtime_not_shared", "")
	resp, body = runtimeRequest(t, teammate, http.MethodPost, browse, `{"path":""}`)
	assertStatusError(t, resp, body, http.StatusConflict, "runtime_offline", "")

	resp, body = runtimeRequest(t, machineOwner, http.MethodPut, sharingPath, `{"sharing_mode":"private","shared_user_ids":[]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("make machine private = %d %s", resp.StatusCode, body)
	}
	resp, body = runtimeRequest(t, teammate, http.MethodPost, browse, `{"path":""}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "runtime_not_shared", "")
	resp, body = runtimeRequest(t, admin, http.MethodGet, "/api/runtimes/"+runtimeID+"/local-skills", "")
	assertStatusError(t, resp, body, http.StatusConflict, "runtime_offline", "")
	// Workspace admins may still bind agents to a private machine.
	createAgent(t, admin, fmt.Sprintf(`{"name":"Private machine agent","runtime_id":%q}`, runtimeID))

	// Rename names the whole machine.
	renamePath := "/api/runtimes/" + runtimeID
	resp, body = runtimeRequest(t, outsider, http.MethodPatch, renamePath, `{"machine_name":"Mine"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	for _, input := range []string{`{"machine_name":"   "}`, `{"name":"Wrong field"}`} {
		resp, body = runtimeRequest(t, machineOwner, http.MethodPatch, renamePath, input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "machine_name")
	}
	resp, body = runtimeRequest(t, admin, http.MethodPatch, renamePath, `{"machine_name":" Build box "}`)
	var renamed service.RegisterRuntimesResult
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &renamed) != nil || len(renamed.Runtimes) != 2 {
		t.Fatalf("rename machine = %d %s", resp.StatusCode, body)
	}
	for _, rt := range machineRuntimes(t, machineOwner, "member-laptop") {
		if rt.MachineName != "Build box" || rt.ReportedMachineName != "Laptop" || rt.SharingMode != "private" {
			t.Fatalf("renamed runtime = %+v", rt)
		}
	}

	for _, tc := range []struct{ method, path, input string }{
		{http.MethodPatch, renamePath, `{"machine_name":"From a run"}`},
		{http.MethodPut, sharingPath, `{"sharing_mode":"workspace"}`},
	} {
		resp, body = f.runRequest(t, tc.method, tc.path, tc.input)
		assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
}
