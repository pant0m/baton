package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"baton/server/internal/service"
)

func TestProjectFoldersCRUDPermissionsAndProjectAssignment(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	admin, adminID := f.member(t, f.ws, "folder-admin@example.com", "admin")
	member, memberID := f.member(t, f.ws, "folder-member@example.com", "member")
	outsider, _ := f.member(t, f.ws, "folder-outsider@example.com", "member")

	// Regular member cannot create a project folder -> 403.
	resp, body := workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodPost,
		"/api/project-folders", `{"name":"Forbidden Folder"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Reject unknown JSON fields on browser route.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/project-folders", `{"name":"Platform","extra":true}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "extra")

	// Admin creates two folders; verify auto-incremented positions and created_by.
	resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodPost,
		"/api/project-folders", `{"name":"Core Infra"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("admin create folder 1 = %d %s", resp.StatusCode, body)
	}
	var folder1 service.ProjectFolder
	if err := json.Unmarshal([]byte(body), &folder1); err != nil {
		t.Fatal(err)
	}
	if folder1.Name != "Core Infra" || folder1.Position != 0 || folder1.CreatedBy != adminID {
		t.Fatalf("folder1 = %+v", folder1)
	}

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/project-folders", `{"name":"Growth"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("owner create folder 2 = %d %s", resp.StatusCode, body)
	}
	var folder2 service.ProjectFolder
	if err := json.Unmarshal([]byte(body), &folder2); err != nil {
		t.Fatal(err)
	}
	if folder2.Position != 1 {
		t.Fatalf("folder2 position = %d, want 1", folder2.Position)
	}

	orderPath := "/api/project-folders/reorder"
	order := fmt.Sprintf(`{"folder_ids":[%q,%q]}`, folder2.ID, folder1.ID)
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodPost, orderPath, order)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodPost, orderPath, order)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("reorder = %d %s", resp.StatusCode, body)
	}
	for _, invalid := range []string{fmt.Sprintf(`{"folder_ids":[%q,%q]}`, folder1.ID, folder1.ID), fmt.Sprintf(`{"folder_ids":[%q]}`, folder1.ID)} {
		resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodPost, orderPath, invalid)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "folder_ids")
	}

	// Regular member can list folders.
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, "", http.MethodGet, "/api/project-folders", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("member list folders = %d %s", resp.StatusCode, body)
	}
	var listEnv struct {
		Folders []service.ProjectFolder `json:"folders"`
	}
	if err := json.Unmarshal([]byte(body), &listEnv); err != nil || len(listEnv.Folders) != 2 {
		t.Fatalf("folders list = %+v, err=%v", listEnv, err)
	}

	if listEnv.Folders[0].ID != folder2.ID || listEnv.Folders[0].Position != 0 || listEnv.Folders[1].ID != folder1.ID || listEnv.Folders[1].Position != 1 {
		t.Fatalf("reordered positions = %+v", listEnv.Folders)
	}

	// Regular non-creator member cannot rename or delete folders -> 403.
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodPatch,
		"/api/project-folders/"+folder1.ID.String(), `{"name":"Hijacked"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodDelete,
		"/api/project-folders/"+folder1.ID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Demote admin to member: as folder1's creator, they can STILL rename folder1, but NOT folder2.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch,
		"/api/members/"+adminID.String(), `{"role":"member"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("demote admin = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodPatch,
		"/api/project-folders/"+folder1.ID.String(), `{"name":"Core Platform"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("creator rename folder1 after demotion = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodPatch,
		"/api/project-folders/"+folder2.ID.String(), `{"name":"Not Mine"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Create a project directly inside folder1, and another project without a folder.
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodPost,
		"/api/projects", fmt.Sprintf(`{"name":"API Gateway","folder_id":%q}`, folder1.ID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project in folder = %d %s", resp.StatusCode, body)
	}
	proj1Fields := projectFields(t, resp, body, http.StatusCreated)
	proj1ID := fieldID(t, proj1Fields["id"])
	if got := fieldID(t, proj1Fields["folder_id"]); got != folder1.ID.String() {
		t.Fatalf("created project folder_id = %q, want %s", got, folder1.ID)
	}

	// Regular member who can edit a workspace project can move it into folder2 and back to null.
	resp, body = member.request(t, http.MethodPatch, "/"+proj1ID, fmt.Sprintf(`{"folder_id":%q}`, folder2.ID))
	proj1Moved := projectFields(t, resp, body, http.StatusOK)
	if got := fieldID(t, proj1Moved["folder_id"]); got != folder2.ID.String() {
		t.Fatalf("moved project folder_id = %q, want %s", got, folder2.ID)
	}

	// Private project: outsider cannot move it into a folder -> 404.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/projects", fmt.Sprintf(`{"name":"Private Proj","visibility":"private","folder_id":%q}`, folder2.ID))
	privProjID := fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])
	resp, body = outsider.request(t, http.MethodPatch, "/"+privProjID, `{"folder_id":null}`)
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// Invalid/non-existent folder_id returns 400 validation on folder_id.
	resp, body = member.request(t, http.MethodPatch, "/"+proj1ID, `{"folder_id":"11111111-1111-4111-8111-111111111111"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "folder_id")

	// Deleting folder2 moves both proj1 and privProj back to folder_id = null in the same transaction.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete,
		"/api/project-folders/"+folder2.ID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("owner delete folder2 = %d %s", resp.StatusCode, body)
	}

	// Verify both projects now have folder_id == null.
	for _, pid := range []string{proj1ID, privProjID} {
		r, b := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/projects/"+pid, "")
		fields := projectFields(t, r, b, http.StatusOK)
		if string(fields["folder_id"]) != "null" {
			t.Fatalf("project %s folder_id after folder delete = %s, want null", pid, string(fields["folder_id"]))
		}
	}

	// Verify creator (even demoted) can delete their own folder1.
	resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodDelete,
		"/api/project-folders/"+folder1.ID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("creator delete folder1 = %d %s", resp.StatusCode, body)
	}
	_ = memberID
}
