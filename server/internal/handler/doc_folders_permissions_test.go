package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestDocFoldersHTTPAndRealtime(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	socket := openRealtime(t, f.projectFixture)

	// Reject unknown JSON fields on folder creation.
	badResp, badBody := collaborationRequest(t, f.projectFixture, http.MethodPost, "/api/doc-folders", `{"name":"Specs","bogus":true}`)
	assertStatusError(t, badResp, badBody, http.StatusBadRequest, "validation", "bogus")

	// Create root + child folders and verify EventDocFolderChanged realtime events.
	rootFolder := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/doc-folders", `{"name":"Product"}`, http.StatusCreated)
	rootFolderID := fieldID(t, rootFolder["id"])
	expectRealtime(t, socket, f.ws, service.EventDocFolderChanged)

	childFolder := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/doc-folders",
		fmt.Sprintf(`{"name":"PRDs","parent_id":%q}`, rootFolderID), http.StatusCreated)
	childFolderID := fieldID(t, childFolder["id"])
	expectRealtime(t, socket, f.ws, service.EventDocFolderChanged)

	// Rename folder via PATCH.
	renamed := collaborationFields(t, f.projectFixture, http.MethodPatch, "/api/doc-folders/"+childFolderID, `{"name":"Specs and PRDs","position":50}`, http.StatusOK)
	issueField(t, renamed, "name", `"Specs and PRDs"`)
	expectRealtime(t, socket, f.ws, service.EventDocFolderChanged)

	// Cycle check on move returns 400 validation.
	cycleResp, cycleBody := collaborationRequest(t, f.projectFixture, http.MethodPost, "/api/doc-folders/"+rootFolderID+"/move",
		fmt.Sprintf(`{"parent_id":%q}`, childFolderID))
	assertStatusError(t, cycleResp, cycleBody, http.StatusBadRequest, "validation", "parent_id")

	// Create doc in folder and filter GET /api/docs?folder_id=...
	docInFolder := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs",
		fmt.Sprintf(`{"title":"Launch Plan","content":"# Plan","folder_id":%q}`, childFolderID), http.StatusCreated)
	docID := fieldID(t, docInFolder["id"])
	issueField(t, docInFolder, "folder_id", jsonString(childFolderID))
	expectRealtime(t, socket, f.ws, service.EventDocChanged)

	listByFolder := collaborationFields(t, f.projectFixture, http.MethodGet, "/api/docs?folder_id="+childFolderID, "", http.StatusOK)
	var listed []service.DocSummary
	if err := json.Unmarshal(listByFolder["docs"], &listed); err != nil || len(listed) != 1 || listed[0].ID.String() != docID {
		t.Fatalf("GET /api/docs?folder_id = %s (%v)", listByFolder["docs"], err)
	}

	// Move doc to root via folder_id:null.
	movedRoot := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs/"+docID+"/move", `{"folder_id":null,"parent_id":null}`, http.StatusOK)
	issueField(t, movedRoot, "folder_id", "null")
	issueField(t, movedRoot, "parent_id", "null")
	expectRealtime(t, socket, f.ws, service.EventDocChanged)

	// Move doc back into childFolder, then delete childFolder -> doc promoted to rootFolder.
	collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs/"+docID+"/move",
		fmt.Sprintf(`{"folder_id":%q}`, childFolderID), http.StatusOK)
	expectRealtime(t, socket, f.ws, service.EventDocChanged)
	delResp := collaborationFields(t, f.projectFixture, http.MethodDelete, "/api/doc-folders/"+childFolderID, "", http.StatusOK)
	issueField(t, delResp, "deleted", "true")
	expectRealtime(t, socket, f.ws, service.EventDocFolderChanged)

	afterDoc := collaborationFields(t, f.projectFixture, http.MethodGet, "/api/docs/"+docID, "", http.StatusOK)
	issueField(t, afterDoc, "folder_id", jsonString(rootFolderID))

	// List folders only contains rootFolder.
	folderList := collaborationFields(t, f.projectFixture, http.MethodGet, "/api/doc-folders", "", http.StatusOK)
	var folders []service.DocFolder
	if err := json.Unmarshal(folderList["folders"], &folders); err != nil || len(folders) != 1 || folders[0].ID.String() != rootFolderID {
		t.Fatalf("GET /api/doc-folders = %s (%v)", folderList["folders"], err)
	}
}

func TestDocAndFolderRunTokenPermissionMatrix(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())

	// Locate Chief of Staff and create a regular worker agent on the same runtime.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) != 1 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chief := agentsEnv.Agents[0]
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"DocWorker","runtime_id":%q}`, rt.ID))

	// Seed a folder, a document (with 2 revisions), and a root comment thread.
	baseFolder := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/doc-folders", `{"name":"Knowledge"}`, http.StatusCreated)
	baseFolderID := fieldID(t, baseFolder["id"])
	secondFolder := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/doc-folders", `{"name":"ArchiveFolder"}`, http.StatusCreated)
	secondFolderID := fieldID(t, secondFolder["id"])

	baseDoc := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs",
		fmt.Sprintf(`{"title":"Handbook","content":"Line one\nLine two","folder_id":%q}`, baseFolderID), http.StatusCreated)
	baseDocID := fieldID(t, baseDoc["id"])
	collaborationFields(t, f.projectFixture, http.MethodPatch, "/api/docs/"+baseDocID,
		`{"expected_revision":1,"content":"Line one\nLine two updated"}`, http.StatusOK)

	humanComment := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs/"+baseDocID+"/comments",
		`{"body":"Initial human review"}`, http.StatusCreated)
	humanCommentID := fieldID(t, humanComment["id"])

	claimTargetRun := func(targetRunID string) protocol.RunExecutionBundle {
		t.Helper()
		claim := protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation}
		for range 12 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", claim)
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil || bundle.RunToken == "" {
				t.Fatalf("claim run = %d %s (want %s)", r.StatusCode, b, targetRunID)
			}
			if bundle.Run.ID.String() == targetRunID {
				return bundle
			}
		}
		t.Fatalf("did not claim run %s", targetRunID)
		return protocol.RunExecutionBundle{}
	}
	finishRun := func(runID uuid.UUID) {
		t.Helper()
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+runID.String()+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "done",
		})
		if r.StatusCode != 200 {
			t.Fatalf("finish run = %d %s", r.StatusCode, b)
		}
	}

	// --- 1. Ordinary non-chief chat run: can READ docs/folders, DENIED (403) on ALL doc/folder/comment mutations ---
	ordChat := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, workerID), http.StatusCreated)
	ordChatID := fieldID(t, nestedFields(t, ordChat["chat"])["id"])
	ordMsg := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+ordChatID+"/messages", `{"body":"check docs"}`, http.StatusCreated)
	ordBundle := claimTargetRun(fieldID(t, nestedFields(t, ordMsg["run"])["id"]))

	// Reads succeed.
	for _, path := range []string{
		"/api/docs",
		"/api/docs/" + baseDocID,
		"/api/docs/" + baseDocID + "/revisions",
		"/api/docs/" + baseDocID + "/comments",
		"/api/doc-folders",
		"/api/search?category=doc&q=Handbook",
	} {
		r, b := f.bearer(t, ordBundle.RunToken, http.MethodGet, path, "")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("ordinary chat GET %s = %d %s, want 200", path, r.StatusCode, b)
		}
	}

	// All mutations are denied with 403.
	for _, tc := range []struct{ method, path, payload string }{
		{http.MethodPost, "/api/docs", `{"title":"Denied"}`},
		{http.MethodPatch, "/api/docs/" + baseDocID, `{"expected_revision":2,"title":"Denied"}`},
		{http.MethodPost, "/api/docs/" + baseDocID + "/edit", `{"old":"Line one","new":"Hacked"}`},
		{http.MethodPost, "/api/docs/" + baseDocID + "/move", `{"parent_id":null,"folder_id":null}`},
		{http.MethodPost, "/api/docs/" + baseDocID + "/rollback", `{"target_revision":1,"expected_revision":2}`},
		{http.MethodDelete, "/api/docs/" + baseDocID, ""},
		{http.MethodPost, "/api/doc-folders", `{"name":"DeniedFolder"}`},
		{http.MethodPatch, "/api/doc-folders/" + baseFolderID, `{"name":"DeniedRename"}`},
		{http.MethodPost, "/api/doc-folders/" + baseFolderID + "/move", `{"parent_id":null}`},
		{http.MethodDelete, "/api/doc-folders/" + baseFolderID, ""},
		{http.MethodPost, "/api/docs/" + baseDocID + "/comments", fmt.Sprintf(`{"body":"Denied reply","parent_id":%q}`, humanCommentID)},
		{http.MethodPatch, "/api/docs/" + baseDocID + "/comments/" + humanCommentID, `{"resolved":true}`},
		{http.MethodDelete, "/api/docs/" + baseDocID + "/comments/" + humanCommentID, ""},
	} {
		r, b := f.bearer(t, ordBundle.RunToken, tc.method, tc.path, tc.payload)
		assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")
	}
	finishRun(ordBundle.Run.ID)

	// Helper verifying allowed mutations + forbidden deletes for privileged run tokens.
	assertAllowedDocRunMatrix := func(label, runToken string, docRev *int) {
		t.Helper()
		// Create folder, update folder, move folder.
		r, b := f.bearer(t, runToken, http.MethodPost, "/api/doc-folders", fmt.Sprintf(`{"name":"%s Folder"}`, label))
		createdFolder := projectFields(t, r, b, http.StatusCreated)
		createdFolderID := fieldID(t, createdFolder["id"])

		r, b = f.bearer(t, runToken, http.MethodPatch, "/api/doc-folders/"+createdFolderID, fmt.Sprintf(`{"name":"%s Folder Renamed"}`, label))
		projectFields(t, r, b, http.StatusOK)

		r, b = f.bearer(t, runToken, http.MethodPost, "/api/doc-folders/"+createdFolderID+"/move", fmt.Sprintf(`{"parent_id":%q}`, secondFolderID))
		projectFields(t, r, b, http.StatusOK)

		// Delete folder MUST be 403 (human-only).
		r, b = f.bearer(t, runToken, http.MethodDelete, "/api/doc-folders/"+createdFolderID, "")
		assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")

		// Create doc in folder, edit, move, restore (rollback).
		r, b = f.bearer(t, runToken, http.MethodPost, "/api/docs", fmt.Sprintf(`{"title":"%s Doc","content":"v1 body","folder_id":%q}`, label, createdFolderID))
		createdDoc := projectFields(t, r, b, http.StatusCreated)
		createdDocID := fieldID(t, createdDoc["id"])

		r, b = f.bearer(t, runToken, http.MethodPost, "/api/docs/"+createdDocID+"/edit", `{"old":"v1 body","new":"v2 body"}`)
		projectFields(t, r, b, http.StatusOK)

		r, b = f.bearer(t, runToken, http.MethodPost, "/api/docs/"+createdDocID+"/move", `{"parent_id":null,"folder_id":null}`)
		projectFields(t, r, b, http.StatusOK)

		r, b = f.bearer(t, runToken, http.MethodPost, "/api/docs/"+createdDocID+"/rollback", `{"target_revision":1,"expected_revision":2}`)
		projectFields(t, r, b, http.StatusOK)

		// Delete doc MUST be 403 (human-only).
		r, b = f.bearer(t, runToken, http.MethodDelete, "/api/docs/"+createdDocID, "")
		assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")

		// Reply in existing comment thread on baseDoc succeeds.
		r, b = f.bearer(t, runToken, http.MethodPost, "/api/docs/"+baseDocID+"/comments",
			fmt.Sprintf(`{"body":"Reply from %s","parent_id":%q}`, label, humanCommentID))
		agentComment := projectFields(t, r, b, http.StatusCreated)
		agentCommentID := fieldID(t, agentComment["id"])

		// Deleting comment MUST be 403 (human-only), even for agent's own comment and even for Chief of Staff!
		r, b = f.bearer(t, runToken, http.MethodDelete, "/api/docs/"+baseDocID+"/comments/"+agentCommentID, "")
		assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")
		r, b = f.bearer(t, runToken, http.MethodDelete, "/api/docs/"+baseDocID+"/comments/"+humanCommentID, "")
		assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")

		// Editing baseDoc also succeeds.
		r, b = f.bearer(t, runToken, http.MethodPatch, "/api/docs/"+baseDocID,
			fmt.Sprintf(`{"expected_revision":%d,"summary":"%s update","content":"Updated by %s"}`, *docRev, label, label))
		projectFields(t, r, b, http.StatusOK)
		*docRev++
	}

	docRev := 2

	// --- 2. Chief of Staff chat run token ---
	chiefChat := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, chief.ID), http.StatusCreated)
	chiefChatID := fieldID(t, nestedFields(t, chiefChat["chat"])["id"])
	chiefMsg := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chiefChatID+"/messages", `{"body":"organize kb"}`, http.StatusCreated)
	chiefBundle := claimTargetRun(fieldID(t, nestedFields(t, chiefMsg["run"])["id"]))
	assertAllowedDocRunMatrix("Chief", chiefBundle.RunToken, &docRev)
	finishRun(chiefBundle.Run.ID)

	// --- 3. Doc-discussion run token (created by mentioning regular worker agent in a doc comment) ---
	discComment := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs/"+baseDocID+"/comments",
		fmt.Sprintf(`{"body":"Please review this","mention_agent_id":%q}`, workerID), http.StatusCreated)
	discRunID := fieldID(t, discComment["run_id"])
	discBundle := claimTargetRun(discRunID)
	assertAllowedDocRunMatrix("Discussion", discBundle.RunToken, &docRev)
	finishRun(discBundle.Run.ID)

	// --- 4. Issue run token ---
	issuePath, _ := f.create(t, fmt.Sprintf(`{"title":"Write docs","assignee":{"type":"agent","id":%q},"status_key":"todo"}`, workerID))
	issueID := strings.TrimPrefix(issuePath, "/")
	r, b := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/issues/"+issueID+"/runs", "")
	var runsEnv struct {
		Runs []struct {
			ID string `json:"id"`
		} `json:"runs"`
	}
	if r.StatusCode != 200 || json.Unmarshal([]byte(b), &runsEnv) != nil || len(runsEnv.Runs) == 0 {
		t.Fatalf("GET issue runs = %d %s", r.StatusCode, b)
	}
	issueBundle := claimTargetRun(runsEnv.Runs[0].ID)
	assertAllowedDocRunMatrix("IssueRun", issueBundle.RunToken, &docRev)
	finishRun(issueBundle.Run.ID)

	// --- 5. Human owner can delete comment, doc, and folder ---
	delComment := collaborationFields(t, f.projectFixture, http.MethodDelete, "/api/docs/"+baseDocID+"/comments/"+humanCommentID, "", http.StatusOK)
	issueField(t, delComment, "deleted", "true")
	delDoc := collaborationFields(t, f.projectFixture, http.MethodDelete, "/api/docs/"+baseDocID, "", http.StatusOK)
	issueField(t, delDoc, "deleted", "true")
	delFolder := collaborationFields(t, f.projectFixture, http.MethodDelete, "/api/doc-folders/"+baseFolderID, "", http.StatusOK)
	issueField(t, delFolder, "deleted", "true")
}

func TestDocAndFolderDeleteRequiresHumanSessionAndOwnership(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token

	ownerFolder := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/doc-folders", `{"name":"OwnerFolder"}`, http.StatusCreated)
	ownerFolderID := fieldID(t, ownerFolder["id"])
	ownerDoc := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs", `{"title":"OwnerDoc","content":"body"}`, http.StatusCreated)
	ownerDocID := fieldID(t, ownerDoc["id"])

	// Personal access token (even for workspace owner) is forbidden from deleting docs or folders.
	r, b := f.bearer(t, f.pat, http.MethodDelete, "/api/docs/"+ownerDocID, "", f.ws.String())
	assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")
	r, b = f.bearer(t, f.pat, http.MethodDelete, "/api/doc-folders/"+ownerFolderID, "", f.ws.String())
	assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")

	// Regular member cannot delete another member's doc or folder, but can delete their own.
	memberClient, memberCSRF := loginClientForEmail(t, f.server, "doc-delete-member@example.test")
	memberUser, err := db.New(f.server.Pool).GetUserByEmail(t.Context(), "doc-delete-member@example.test")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, f.server.Pool, f.ws, memberUser.ID, service.RoleMember)

	r, b = workspaceResourceRequest(t, memberClient, f.server, f.ws, memberCSRF, http.MethodDelete, "/api/docs/"+ownerDocID, "")
	assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")
	r, b = workspaceResourceRequest(t, memberClient, f.server, f.ws, memberCSRF, http.MethodDelete, "/api/doc-folders/"+ownerFolderID, "")
	assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")

	// Member creates and deletes their own doc and folder via signed-in browser session.
	r, b = workspaceResourceRequest(t, memberClient, f.server, f.ws, memberCSRF, http.MethodPost, "/api/doc-folders", `{"name":"MemberFolder"}`)
	memberFolder := projectFields(t, r, b, http.StatusCreated)
	memberFolderID := fieldID(t, memberFolder["id"])
	r, b = workspaceResourceRequest(t, memberClient, f.server, f.ws, memberCSRF, http.MethodPost, "/api/docs", `{"title":"MemberDoc","content":"hi"}`)
	memberDoc := projectFields(t, r, b, http.StatusCreated)
	memberDocID := fieldID(t, memberDoc["id"])

	r, b = workspaceResourceRequest(t, memberClient, f.server, f.ws, memberCSRF, http.MethodDelete, "/api/docs/"+memberDocID, "")
	projectFields(t, r, b, http.StatusOK)
	r, b = workspaceResourceRequest(t, memberClient, f.server, f.ws, memberCSRF, http.MethodDelete, "/api/doc-folders/"+memberFolderID, "")
	projectFields(t, r, b, http.StatusOK)
}
