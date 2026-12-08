package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

type issueDuplicateSummaryPayload struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	StatusKey  string    `json:"status_key"`
}

func decodeIssueDuplicates(t *testing.T, raw json.RawMessage) []issueDuplicateSummaryPayload {
	t.Helper()
	var out []issueDuplicateSummaryPayload
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode duplicates %s: %v", raw, err)
	}
	return out
}

func TestIssueReverseDuplicatesAndVisibility(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	peerFixture, _ := f.member(t, f.ws, "rev-dup-peer@example.com", "member")
	peer := issueFixture{peerFixture}

	canonicalPath, canonical := f.create(t, `{"title":"Canonical Issue"}`)
	var canonicalIdent string
	_ = json.Unmarshal(canonical["identifier"], &canonicalIdent)

	// Starts with empty duplicates array.
	if dups := decodeIssueDuplicates(t, canonical["duplicates"]); len(dups) != 0 {
		t.Fatalf("initial duplicates = %+v, want empty", dups)
	}

	// Create a public duplicate and a private-project duplicate pointing to canonical.
	pubDupPath, pubDup := f.create(t, `{"title":"Public Duplicate"}`)
	pubDupID := uuid.MustParse(fieldID(t, pubDup["id"]))
	var pubDupIdent string
	_ = json.Unmarshal(pubDup["identifier"], &pubDupIdent)

	privProj, _ := f.projectFixture.create(t, `{"name":"Secret Dup Project","visibility":"private"}`)
	privDupPath, privDup := f.create(t, fmt.Sprintf(`{"title":"Private Duplicate","project_id":%q}`, strings.TrimPrefix(privProj, "/")))
	privDupID := uuid.MustParse(fieldID(t, privDup["id"]))

	f.write(t, "POST", pubDupPath+"/duplicate", fmt.Sprintf(`{"duplicate_of":%q}`, canonicalIdent), http.StatusOK)
	f.write(t, "POST", privDupPath+"/duplicate", fmt.Sprintf(`{"duplicate_of":%q}`, canonicalIdent), http.StatusOK)

	// Owner sees both duplicates (with id, identifier, title, status_key).
	ownerCanonical := f.write(t, "GET", canonicalPath, "", http.StatusOK)
	ownerDups := decodeIssueDuplicates(t, ownerCanonical["duplicates"])
	if len(ownerDups) != 2 {
		t.Fatalf("owner duplicates = %+v, want 2", ownerDups)
	}
	if ownerDups[0].ID != pubDupID || ownerDups[0].Identifier != pubDupIdent || ownerDups[0].Title != "Public Duplicate" || ownerDups[0].StatusKey != "cancelled" {
		t.Fatalf("owner public dup = %+v", ownerDups[0])
	}
	if ownerDups[1].ID != privDupID || ownerDups[1].Title != "Private Duplicate" {
		t.Fatalf("owner private dup = %+v", ownerDups[1])
	}

	// Peer (not in private project) sees ONLY the public duplicate — private duplicate never leaks!
	peerCanonical := peer.write(t, "GET", canonicalPath, "", http.StatusOK)
	peerDups := decodeIssueDuplicates(t, peerCanonical["duplicates"])
	if len(peerDups) != 1 || peerDups[0].ID != pubDupID {
		t.Fatalf("peer duplicates = %+v, want only public dup %s", peerDups, pubDupID)
	}

	// Realtime issue:updated on canonical also filters out private duplicates for peer.
	ownerConn := openRealtime(t, f.projectFixture)
	peerConn := openRealtime(t, peer.projectFixture)
	f.write(t, "PATCH", canonicalPath, `{"title":"Canonical Renamed","revision":1}`, http.StatusOK)
	ownerEvt := expectRealtime(t, ownerConn, f.ws, service.EventIssueUpdated, service.EventActivityCreated)[0]
	peerEvt := expectRealtime(t, peerConn, f.ws, service.EventIssueUpdated, service.EventActivityCreated)[0]
	if got := decodeIssueDuplicates(t, nestedFields(t, ownerEvt.Payload)["duplicates"]); len(got) != 2 {
		t.Fatalf("owner realtime duplicates = %+v, want 2", got)
	}
	if got := decodeIssueDuplicates(t, nestedFields(t, peerEvt.Payload)["duplicates"]); len(got) != 1 || got[0].ID != pubDupID {
		t.Fatalf("peer realtime duplicates = %+v, want only public dup", got)
	}

	// When peer (who cannot see private duplicate) updates canonical, owner's realtime snapshot
	// still preserves the private duplicate via unfiltered allDuplicates.
	peer.write(t, "PATCH", canonicalPath, `{"title":"Peer Edited Canonical","revision":2}`, http.StatusOK)
	ownerEvtAfterPeer := expectRealtime(t, ownerConn, f.ws, service.EventIssueUpdated, service.EventActivityCreated)[0]
	if got := decodeIssueDuplicates(t, nestedFields(t, ownerEvtAfterPeer.Payload)["duplicates"]); len(got) != 2 {
		t.Fatalf("owner realtime duplicates after peer edit = %+v, want 2", got)
	}

	// Clearing duplicate mark removes it from reverse duplicates.
	f.write(t, "POST", pubDupPath+"/duplicate", `{"duplicate_of":null}`, http.StatusOK)
	peerAfterClear := peer.write(t, "GET", canonicalPath, "", http.StatusOK)
	if dups := decodeIssueDuplicates(t, peerAfterClear["duplicates"]); len(dups) != 0 {
		t.Fatalf("peer duplicates after clear = %+v, want empty", dups)
	}
}

func TestIssueManageOtherSubscribersPermissionsAndVisibility(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	adminFix, _ := f.member(t, f.ws, "sub-admin@example.com", "admin")
	assigneeFix, assigneeID := f.member(t, f.ws, "sub-assignee@example.com", "member")
	ownerRoleFix, issueOwnerID := f.member(t, f.ws, "sub-issue-owner@example.com", "member")
	otherFix, otherID := f.member(t, f.ws, "sub-other@example.com", "member")
	targetFix, targetID := f.member(t, f.ws, "sub-target@example.com", "member")
	admin := issueFixture{adminFix}
	assignee := issueFixture{assigneeFix}
	issueOwner := issueFixture{ownerRoleFix}
	other := issueFixture{otherFix}
	_ = targetFix

	// Create an outsider user in a different workspace.
	outsiderClient, _ := loginOtherTokenUser(t, f.server)
	meResp, meBody := authRequest(t, outsiderClient, f.server, http.MethodGet, "/api/me", "", "")
	var outsiderMe struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if meResp.StatusCode != http.StatusOK || json.Unmarshal([]byte(meBody), &outsiderMe) != nil {
		t.Fatalf("outsider GET /api/me = %d %s", meResp.StatusCode, meBody)
	}
	outsiderID := uuid.MustParse(outsiderMe.User.ID)

	issuePath, _ := f.create(t, fmt.Sprintf(
		`{"title":"Sub Management","assignee":{"type":"member","id":%q},"owner_id":%q}`,
		assigneeID, issueOwnerID,
	))

	// Invalid UUID returns 400 validation on field user_id, unknown JSON body rejected with 400.
	resp, body := f.request(t, "PUT", issuePath+"/subscribers/not-a-uuid", "")
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "user_id")
	resp, body = f.request(t, "PUT", issuePath+"/subscribers/"+targetID.String(), `{"extra":true}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "extra")

	// Non-admin, non-assignee, non-owner member CANNOT manage another subscriber -> 403.
	resp, body = other.request(t, "PUT", issuePath+"/subscribers/"+targetID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = other.request(t, "DELETE", issuePath+"/subscribers/"+assigneeID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Non-admin member CAN still toggle themselves via PUT/DELETE.
	selfAdd := other.write(t, "PUT", issuePath+"/subscribers/"+otherID.String(), "", http.StatusOK)
	issueField(t, selfAdd, "subscribed", "true")
	selfDel := other.write(t, "DELETE", issuePath+"/subscribers/"+otherID.String(), "", http.StatusOK)
	issueField(t, selfDel, "subscribed", "false")

	// Workspace admin can add and remove target.
	addedByAdmin := admin.write(t, "PUT", issuePath+"/subscribers/"+targetID.String(), "", http.StatusOK)
	var subIDs []uuid.UUID
	if err := json.Unmarshal(addedByAdmin["subscriber_ids"], &subIDs); err != nil || !slices.Contains(subIDs, targetID) {
		t.Fatalf("admin add subscriber_ids = %s, %v", addedByAdmin["subscriber_ids"], err)
	}
	removedByAdmin := admin.write(t, "DELETE", issuePath+"/subscribers/"+targetID.String(), "", http.StatusOK)
	if err := json.Unmarshal(removedByAdmin["subscriber_ids"], &subIDs); err != nil || slices.Contains(subIDs, targetID) {
		t.Fatalf("admin remove subscriber_ids = %s, %v", removedByAdmin["subscriber_ids"], err)
	}

	// Issue assignee can add and remove target.
	assignee.write(t, "PUT", issuePath+"/subscribers/"+targetID.String(), "", http.StatusOK)
	assignee.write(t, "DELETE", issuePath+"/subscribers/"+targetID.String(), "", http.StatusOK)

	// Issue owner can add and remove target.
	issueOwner.write(t, "PUT", issuePath+"/subscribers/"+targetID.String(), "", http.StatusOK)
	issueOwner.write(t, "DELETE", issuePath+"/subscribers/"+targetID.String(), "", http.StatusOK)

	// Workspace owner cannot subscribe a non-member outsider -> 403.
	resp, body = f.request(t, "PUT", issuePath+"/subscribers/"+outsiderID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = f.request(t, "DELETE", issuePath+"/subscribers/"+outsiderID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Private project: cannot subscribe a workspace member who cannot see the private project -> 403.
	privProj, _ := f.projectFixture.create(t, `{"name":"Private Sub Proj","visibility":"private"}`)
	privProjID := strings.TrimPrefix(privProj, "/")
	privIssuePath, _ := f.create(t, fmt.Sprintf(`{"title":"Private Sub Issue","project_id":%q}`, privProjID))

	// targetID is a workspace member, NOT a member of privProj -> 403!
	resp, body = f.request(t, "PUT", privIssuePath+"/subscribers/"+targetID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	// Add targetID to privProj -> now owner CAN subscribe targetID!
	collaborationFields(t, f.projectFixture, http.MethodPost, "/api/projects/"+privProjID+"/members",
		fmt.Sprintf(`{"user_id":%q,"role":"member"}`, targetID), http.StatusCreated)
	addedPriv := f.write(t, "PUT", privIssuePath+"/subscribers/"+targetID.String(), "", http.StatusOK)
	if err := json.Unmarshal(addedPriv["subscriber_ids"], &subIDs); err != nil || !slices.Contains(subIDs, targetID) {
		t.Fatalf("private project add visible member = %s, %v", addedPriv["subscriber_ids"], err)
	}

	// Chief of Staff inherits triggering member's permissions: admin's Chief succeeds, other's Chief gets 403.
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	resp, agentsBody := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(agentsBody), &agentsEnv) != nil || len(agentsEnv.Agents) == 0 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, agentsBody)
	}
	chiefID := agentsEnv.Agents[0].ID.String()

	claimChief := func(user projectFixture, prompt string) protocol.RunExecutionBundle {
		t.Helper()
		c := collaborationFields(t, user, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, chiefID), 201)
		chatID := fieldID(t, nestedFields(t, c["chat"])["id"])
		m := collaborationFields(t, user, http.MethodPost, "/api/chats/"+chatID+"/messages", fmt.Sprintf(`{"body":%q}`, prompt), 201)
		runID := fieldID(t, nestedFields(t, m["run"])["id"])
		for range 12 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil {
				t.Fatalf("claim run = %d %s", r.StatusCode, b)
			}
			if bundle.Run.ID.String() == runID {
				return bundle
			}
			daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
				RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "skip",
			})
		}
		t.Fatalf("did not claim chat run %s", runID)
		return protocol.RunExecutionBundle{}
	}

	otherChief := claimChief(otherFix, "subscribe someone")
	resp, body = f.bearer(t, otherChief.RunToken, http.MethodPut, "/api/issues"+issuePath+"/subscribers/"+targetID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	adminChief := claimChief(adminFix, "subscribe target")
	resp, body = f.bearer(t, adminChief.RunToken, http.MethodPut, "/api/issues"+issuePath+"/subscribers/"+targetID.String(), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin chief PUT subscriber = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, adminChief.RunToken, http.MethodDelete, "/api/issues"+issuePath+"/subscribers/"+targetID.String(), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin chief DELETE subscriber = %d %s", resp.StatusCode, body)
	}
}
