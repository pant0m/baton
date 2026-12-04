package handler_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestIssueDescendantRunsAndUsage(t *testing.T) {
	f := newIssueFixture(t)
	peerFixture, _ := f.member(t, f.ws, "desc-runs-peer@example.com", "member")
	peer := issueFixture{peerFixture}

	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())
	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"DescRunsAgent","runtime_id":%q}`, rt.ID))

	runAndFinish := func(issueID string, inputTokens, outputTokens int64, cost float64) uuid.UUID {
		t.Helper()
		f.server.Clock.Advance(time.Second)
		code, claimBody := daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/claim", protocol.ClaimRequest{
			RuntimeID: rt.ID, Generation: rt.Generation,
		})
		if code.StatusCode != http.StatusOK {
			t.Fatalf("claim run for %s = %d %s", issueID, code.StatusCode, claimBody)
		}
		var bundle protocol.RunExecutionBundle
		if err := json.Unmarshal([]byte(claimBody), &bundle); err != nil {
			t.Fatal(err)
		}
		if bundle.Issue.ID.String() != issueID {
			t.Fatalf("claimed run for issue %s, want %s", bundle.Issue.ID, issueID)
		}
		daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/start", protocol.StartRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation,
		})
		daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/usage", protocol.UsageReportRequest{
			RuntimeID:  rt.ID,
			Generation: rt.Generation,
			Usage: []protocol.UsageSnapshot{{
				Provider: "vendor-a", Model: "model-x",
				InputTokens: inputTokens, OutputTokens: outputTokens, TotalTokens: inputTokens + outputTokens,
				CostUSD: &cost,
			}},
		})
		f.server.Clock.Advance(time.Second)
		daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed",
		})
		return bundle.Run.ID
	}

	// Build tree: root -> child -> grandchild, plus root -> privateChild (in private project).
	rootPath, root := f.create(t, fmt.Sprintf(`{"title":"Root Task","assignee":{"type":"agent","id":%q}}`, agentID))
	rootID := fieldID(t, root["id"])
	var rootIdent string
	_ = json.Unmarshal(root["identifier"], &rootIdent)
	rootRunID := runAndFinish(rootID, 100, 50, 0.10)

	_, child := f.create(t, fmt.Sprintf(`{"title":"Child Task","parent_id":%q,"assignee":{"type":"agent","id":%q}}`, rootID, agentID))
	childID := fieldID(t, child["id"])
	var childIdent string
	_ = json.Unmarshal(child["identifier"], &childIdent)
	childRunID := runAndFinish(childID, 200, 100, 0.25)

	_, grand := f.create(t, fmt.Sprintf(`{"title":"Grandchild Task","parent_id":%q,"assignee":{"type":"agent","id":%q}}`, childID, agentID))
	grandID := fieldID(t, grand["id"])
	var grandIdent string
	_ = json.Unmarshal(grand["identifier"], &grandIdent)
	grandRunID := runAndFinish(grandID, 300, 150, 0.40)

	privProj, _ := f.projectFixture.create(t, `{"name":"Hidden Subtree Project","visibility":"private"}`)
	privProjID := strings.TrimPrefix(privProj, "/")
	_, privChild := f.create(t, fmt.Sprintf(`{"title":"Private Child","parent_id":%q,"project_id":%q,"assignee":{"type":"agent","id":%q}}`, rootID, privProjID, agentID))
	privChildID := fieldID(t, privChild["id"])
	privRunID := runAndFinish(privChildID, 400, 200, 0.50)

	// Unrelated sibling issue must never appear.
	_, unrelated := f.create(t, fmt.Sprintf(`{"title":"Unrelated Task","assignee":{"type":"agent","id":%q}}`, agentID))
	unrelatedRunID := runAndFinish(fieldID(t, unrelated["id"]), 500, 250, 0.99)

	// 1. Validation errors on invalid include_descendants or /api/runs.
	resp, body := f.request(t, "GET", rootPath+"/runs?include_descendants=yes", "")
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "include_descendants")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/runs?include_descendants=true", "")
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "include_descendants")
	resp, body = f.request(t, "GET", rootPath+"/usage?include_descendants=1", "")
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "include_descendants")

	// 2. Default GET /api/issues/{id}/runs stays unchanged (only root run, no extra descendant keys).
	defaultResp := f.write(t, "GET", rootPath+"/runs", "", http.StatusOK)
	var defaultRuns []map[string]json.RawMessage
	if err := json.Unmarshal(defaultResp["runs"], &defaultRuns); err != nil {
		t.Fatal(err)
	}
	if len(defaultRuns) != 1 || fieldID(t, defaultRuns[0]["id"]) != rootRunID.String() {
		t.Fatalf("default runs = %s, want only root run %s", defaultResp["runs"], rootRunID)
	}
	for _, forbiddenKey := range []string{"issue_identifier", "issue_title", "total_tokens"} {
		if _, present := defaultRuns[0][forbiddenKey]; present {
			t.Fatalf("default run unexpectedly included key %q: %s", forbiddenKey, defaultResp["runs"])
		}
	}

	// 3. Owner GET /api/issues/{id}/runs?include_descendants=true returns root + child + grandchild + privateChild.
	descResp := f.write(t, "GET", rootPath+"/runs?include_descendants=true", "", http.StatusOK)
	type descRun struct {
		ID              uuid.UUID `json:"id"`
		IssueID         uuid.UUID `json:"issue_id"`
		IssueIdentifier string    `json:"issue_identifier"`
		IssueTitle      string    `json:"issue_title"`
		TotalTokens     *int64    `json:"total_tokens"`
		CostUSD         *float64  `json:"cost_usd"`
	}
	var ownerRuns []descRun
	if err := json.Unmarshal(descResp["runs"], &ownerRuns); err != nil {
		t.Fatal(err)
	}
	if len(ownerRuns) != 4 {
		t.Fatalf("owner descendant runs count = %d, want 4 (%+v)", len(ownerRuns), ownerRuns)
	}
	byID := make(map[uuid.UUID]descRun, len(ownerRuns))
	for _, r := range ownerRuns {
		byID[r.ID] = r
		if r.ID == unrelatedRunID {
			t.Fatalf("unrelated run leaked into descendant runs")
		}
	}
	if byID[rootRunID].IssueIdentifier != rootIdent || byID[rootRunID].IssueTitle != "Root Task" || byID[rootRunID].TotalTokens == nil || *byID[rootRunID].TotalTokens != 150 {
		t.Fatalf("root descendant run = %+v", byID[rootRunID])
	}
	if byID[childRunID].IssueIdentifier != childIdent || byID[childRunID].TotalTokens == nil || *byID[childRunID].TotalTokens != 300 {
		t.Fatalf("child descendant run = %+v", byID[childRunID])
	}
	if byID[grandRunID].IssueIdentifier != grandIdent || byID[grandRunID].TotalTokens == nil || *byID[grandRunID].TotalTokens != 450 {
		t.Fatalf("grandchild descendant run = %+v", byID[grandRunID])
	}
	if _, ok := byID[privRunID]; !ok {
		t.Fatalf("owner should see private child run %s", privRunID)
	}

	// Pagination with limit=2 + cursor returns all 4 runs without duplicates.
	page1 := f.write(t, "GET", rootPath+"/runs?include_descendants=true&limit=2", "", http.StatusOK)
	var p1Runs []descRun
	_ = json.Unmarshal(page1["runs"], &p1Runs)
	var nextCursor *string
	_ = json.Unmarshal(page1["next_cursor"], &nextCursor)
	if len(p1Runs) != 2 || nextCursor == nil || *nextCursor == "" {
		t.Fatalf("page1 = %d runs, cursor=%v", len(p1Runs), nextCursor)
	}
	page2 := f.write(t, "GET", rootPath+"/runs?include_descendants=true&limit=2&cursor="+*nextCursor, "", http.StatusOK)
	var p2Runs []descRun
	_ = json.Unmarshal(page2["runs"], &p2Runs)
	if len(p2Runs) != 2 {
		t.Fatalf("page2 = %d runs, want 2", len(p2Runs))
	}
	seenIDs := []uuid.UUID{p1Runs[0].ID, p1Runs[1].ID}
	for _, r := range p2Runs {
		if slices.Contains(seenIDs, r.ID) {
			t.Fatalf("duplicate run across pages: %s", r.ID)
		}
		seenIDs = append(seenIDs, r.ID)
	}

	// 4. Peer (not in private project) sees only the 3 public runs, NOT privateChild's run.
	peerDescResp := peer.write(t, "GET", rootPath+"/runs?include_descendants=true", "", http.StatusOK)
	var peerRuns []descRun
	_ = json.Unmarshal(peerDescResp["runs"], &peerRuns)
	if len(peerRuns) != 3 {
		t.Fatalf("peer descendant runs = %d, want 3 (%+v)", len(peerRuns), peerRuns)
	}
	for _, r := range peerRuns {
		if r.ID == privRunID {
			t.Fatalf("private child run leaked to non-member peer")
		}
	}

	// 5. Issue usage: default vs include_descendants=true (and peer visibility filter).
	type usageResp struct {
		Totals struct {
			RunCount    int64    `json:"run_count"`
			TotalTokens int64    `json:"total_tokens"`
			CostUSD     *float64 `json:"cost_usd"`
		} `json:"totals"`
	}
	decodeUsage := func(m map[string]json.RawMessage) usageResp {
		t.Helper()
		raw, _ := json.Marshal(m)
		var out usageResp
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	defUsage := decodeUsage(f.write(t, "GET", rootPath+"/usage", "", http.StatusOK))
	if defUsage.Totals.RunCount != 1 || defUsage.Totals.TotalTokens != 150 || defUsage.Totals.CostUSD == nil || math.Abs(*defUsage.Totals.CostUSD-0.10) > 1e-6 {
		t.Fatalf("default usage = %+v, want 1 run / 150 tokens / 0.10", defUsage.Totals)
	}
	ownerDescUsage := decodeUsage(f.write(t, "GET", rootPath+"/usage?include_descendants=true", "", http.StatusOK))
	if ownerDescUsage.Totals.RunCount != 4 || ownerDescUsage.Totals.TotalTokens != 1500 || ownerDescUsage.Totals.CostUSD == nil || math.Abs(*ownerDescUsage.Totals.CostUSD-1.25) > 1e-6 {
		t.Fatalf("owner descendant usage = %+v, want 4 runs / 1500 tokens / 1.25", ownerDescUsage.Totals)
	}
	peerDescUsage := decodeUsage(peer.write(t, "GET", rootPath+"/usage?include_descendants=true", "", http.StatusOK))
	if peerDescUsage.Totals.RunCount != 3 || peerDescUsage.Totals.TotalTokens != 900 || peerDescUsage.Totals.CostUSD == nil || math.Abs(*peerDescUsage.Totals.CostUSD-0.75) > 1e-6 {
		t.Fatalf("peer descendant usage = %+v, want 3 runs / 900 tokens / 0.75", peerDescUsage.Totals)
	}

	// 6. Depth bound: chain to depth 11; depth 11 issue's run is excluded (max depth = 10).
	parentID := grandID // already at depth 2
	var depth10ID, depth11ID string
	for depth := 3; depth <= 11; depth++ {
		var body string
		if depth == 10 || depth == 11 {
			body = fmt.Sprintf(`{"title":"Depth %d","parent_id":%q,"assignee":{"type":"agent","id":%q}}`, depth, parentID, agentID)
		} else {
			body = fmt.Sprintf(`{"title":"Depth %d","parent_id":%q}`, depth, parentID)
		}
		_, node := f.create(t, body)
		parentID = fieldID(t, node["id"])
		if depth == 10 {
			depth10ID = parentID
		}
		if depth == 11 {
			depth11ID = parentID
		}
	}
	depth10RunID := runAndFinish(depth10ID, 10, 10, 0.01)
	depth11RunID := runAndFinish(depth11ID, 20, 20, 0.02)

	deepResp := f.write(t, "GET", rootPath+"/runs?include_descendants=true&limit=50", "", http.StatusOK)
	var deepRuns []descRun
	_ = json.Unmarshal(deepResp["runs"], &deepRuns)
	var hasD10, hasD11 bool
	for _, r := range deepRuns {
		if r.ID == depth10RunID {
			hasD10 = true
		}
		if r.ID == depth11RunID {
			hasD11 = true
		}
	}
	if !hasD10 || hasD11 {
		t.Fatalf("depth boundary check: hasD10=%v (want true), hasD11=%v (want false)", hasD10, hasD11)
	}

	// 7. Cycle safety: corrupt parent_id of root to point to child directly in DB; query terminates cleanly.
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE issues SET parent_id = $1 WHERE workspace_id = $2 AND id = $3`, childID, f.ws, rootID); err != nil {
		t.Fatalf("inject cycle: %v", err)
	}
	cycleResp := f.write(t, "GET", rootPath+"/runs?include_descendants=true", "", http.StatusOK)
	var cycleRuns []descRun
	if err := json.Unmarshal(cycleResp["runs"], &cycleRuns); err != nil || len(cycleRuns) == 0 {
		t.Fatalf("cycle-safe descendant runs = %s, err = %v", cycleResp["runs"], err)
	}
}
