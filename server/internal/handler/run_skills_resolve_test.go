package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestDaemonSkillBundlesAndResolveEndpoint(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())

	// Second runtime in same workspace (different machine) to test wrong-runtime rejection.
	secondReg := testDaemonRegistration()
	secondReg.MachineID = "machine-other-rt"
	secondReg.MachineName = "Other Machine"
	secondRT := registerTestDaemon(t, f.projectFixture, f.pat, secondReg)

	// Other workspace with its own runtime and skill to test cross-workspace isolation.
	otherWS := f.projectFixture.otherWorkspace(t)
	otherF := f.projectFixture
	otherF.ws = otherWS
	otherWSReg := testDaemonRegistration()
	otherWSReg.MachineID = "machine-other-ws"
	otherWSRT := registerTestDaemon(t, otherF, f.pat, otherWSReg)
	otherSkillFields := collaborationFields(t, otherF, http.MethodPost, "/api/skills",
		`{"name":"other-ws-skill","description":"Secret other WS skill","content":"# Other\nSecret.\n"}`, 201)
	otherSkillID := uuid.MustParse(fieldID(t, otherSkillFields["id"]))

	// Find seeded Chief of Staff and bind a workspace skill.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) != 1 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chief := agentsEnv.Agents[0]

	boundSkillFields := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/skills",
		`{"name":"deploy-guide","description":"Deployment rules","content":"# Deploy\nCheck staging.\n","files":[{"rel_path":"steps.md","content":"step 1"}]}`, 201)
	boundSkillID := uuid.MustParse(fieldID(t, boundSkillFields["id"]))
	resp, body = collaborationRequest(t, f.projectFixture, http.MethodPut, "/api/agents/"+chief.ID.String()+"/skills/"+boundSkillID.String(), `{"enabled":true}`)
	if resp.StatusCode != 200 {
		t.Fatalf("bind skill = %d %s", resp.StatusCode, body)
	}
	slashSkillFields := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/skills",
		`{"name":"triage-now","description":"Quick triage","content":"# Triage\nSort priority.\n"}`, 201)
	slashSkillID := uuid.MustParse(fieldID(t, slashSkillFields["id"]))

	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"OrdinaryWorker","runtime_id":%q}`, rt.ID))

	newCaps := []string{protocol.DaemonCapabilitySkillBundlesV1, protocol.DaemonCapabilityPlatformSkillV1}
	claimByID := func(runID string, caps []string) protocol.RunExecutionBundle {
		t.Helper()
		for range 8 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{
				RuntimeID:    rt.ID,
				Generation:   rt.Generation,
				Capabilities: caps,
			})
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil {
				t.Fatalf("claim = %d %s", r.StatusCode, b)
			}
			if bundle.Run.ID.String() == runID {
				return bundle
			}
			daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
				RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed",
			})
		}
		t.Fatalf("did not claim run %s", runID)
		return protocol.RunExecutionBundle{}
	}

	// 1. New daemon claims a Chief issue run -> SkillRefs + receipt lists built-in and workspace skill.
	_, chiefIssue := f.create(t, fmt.Sprintf(`{"title":"Chief issue","status_key":"todo","assignee":{"type":"agent","id":%q}}`, chief.ID))
	chiefIssueID := fieldID(t, chiefIssue["id"])
	var chiefIssueRunID string
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT id::text FROM runs WHERE workspace_id = $1 AND issue_id = $2", f.ws, chiefIssueID).Scan(&chiefIssueRunID); err != nil {
		t.Fatal(err)
	}
	issueBundle := claimByID(chiefIssueRunID, newCaps)
	if len(issueBundle.Skills) != 0 || len(issueBundle.SkillRefs) != 2 {
		t.Fatalf("new daemon issue skills=%d refs=%d", len(issueBundle.Skills), len(issueBundle.SkillRefs))
	}
	if issueBundle.SkillRefs[0].ID != protocol.ChiefOfStaffSkillID || issueBundle.SkillRefs[1].ID != boundSkillID {
		t.Fatalf("unexpected issue SkillRefs: %+v", issueBundle.SkillRefs)
	}
	_, receipt, _ := receiptRunDetail(t, f.projectFixture, issueBundle.Run.ID)
	if receipt == nil || len(receipt.Skills) != 2 ||
		receipt.Skills[0].ID != protocol.ChiefOfStaffSkillID || receipt.Skills[0].Name != protocol.ChiefOfStaffSkillName ||
		receipt.Skills[1].ID != boundSkillID || receipt.Skills[1].FileCount != 1 {
		t.Fatalf("chief issue receipt.Skills = %+v", receipt)
	}
	daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+issueBundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed",
	})

	// 2. Old daemon (no capabilities) claims a Chief chat run with /slash skill -> full inline skills, no SkillRefs, no PlatformInstructions.
	createdChat := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, chief.ID), 201)
	chatID := fieldID(t, nestedFields(t, createdChat["chat"])["id"])
	msg1 := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chatID+"/messages",
		`{"body":"Old daemon turn","skill_slug":"triage-now"}`, 201)
	oldRunID := fieldID(t, nestedFields(t, msg1["run"])["id"])
	oldBundle := claimByID(oldRunID, nil)
	if len(oldBundle.SkillRefs) != 0 || oldBundle.PlatformInstructions != nil || oldBundle.Chat == nil || oldBundle.Chat.RequestedSkillRef != nil {
		t.Fatalf("old daemon received new fields: refs=%+v platform=%+v chat=%+v", oldBundle.SkillRefs, oldBundle.PlatformInstructions, oldBundle.Chat)
	}
	if len(oldBundle.Skills) != 2 || oldBundle.Skills[0].ID != protocol.ChiefOfStaffSkillID || oldBundle.Skills[0].Content == "" ||
		oldBundle.Skills[1].ID != boundSkillID || oldBundle.Chat.RequestedSkill == nil || oldBundle.Chat.RequestedSkill.ID != slashSkillID {
		t.Fatalf("old daemon inline skills mismatch: skills=%+v requested=%+v", oldBundle.Skills, oldBundle.Chat.RequestedSkill)
	}
	daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+oldBundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "ok",
	})

	// 3. New daemon claims Chief chat run -> SkillRefs + RequestedSkillRef + PlatformInstructions + HTTP resolve!
	msg2 := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chatID+"/messages",
		`{"body":"New daemon turn","skill_slug":"triage-now"}`, 201)
	newRunID := fieldID(t, nestedFields(t, msg2["run"])["id"])
	newBundle := claimByID(newRunID, newCaps)
	if len(newBundle.Skills) != 0 || newBundle.Chat == nil || newBundle.Chat.RequestedSkill != nil {
		t.Fatalf("new daemon chat got inline skills")
	}
	if len(newBundle.SkillRefs) != 2 || newBundle.Chat.RequestedSkillRef == nil || newBundle.Chat.RequestedSkillRef.ID != slashSkillID {
		t.Fatalf("new daemon chat refs=%+v requestedRef=%+v", newBundle.SkillRefs, newBundle.Chat.RequestedSkillRef)
	}
	if newBundle.PlatformInstructions == nil || !strings.Contains(newBundle.PlatformInstructions.SystemSection, "Chief of Staff") ||
		!strings.Contains(newBundle.PlatformInstructions.ChatModeSection, "Execution mode: CONFIRM FIRST") {
		t.Fatalf("new daemon PlatformInstructions = %+v", newBundle.PlatformInstructions)
	}

	resolvePath := "/api/daemon/runs/" + newBundle.Run.ID.String() + "/skills/resolve"
	validRefs := []protocol.ResolveRunSkillRef{
		{ID: newBundle.SkillRefs[0].ID, Source: newBundle.SkillRefs[0].Source, ContentHash: newBundle.SkillRefs[0].ContentHash},
		{ID: newBundle.SkillRefs[1].ID, Source: newBundle.SkillRefs[1].Source, ContentHash: newBundle.SkillRefs[1].ContentHash},
		{ID: newBundle.Chat.RequestedSkillRef.ID, Source: newBundle.Chat.RequestedSkillRef.Source, ContentHash: newBundle.Chat.RequestedSkillRef.ContentHash},
	}

	// Browser session cookie (not PAT) is forbidden.
	validReqJSON, _ := json.Marshal(protocol.ResolveRunSkillsRequest{RuntimeID: rt.ID, Generation: rt.Generation, Refs: validRefs})
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, resolvePath, string(validReqJSON))
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// Run token is rejected on daemon routes.
	resp, body = f.bearer(t, newBundle.RunToken, http.MethodPost, resolvePath, string(validReqJSON))
	if resp.StatusCode != 401 && resp.StatusCode != 403 {
		t.Fatalf("run token on resolve endpoint = %d %s, want 401/403", resp.StatusCode, body)
	}

	// Validation errors return HTTP 400 validation + field.
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	assertStatusError(t, resp, body, 400, "validation", "refs")
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{Generation: rt.Generation, Refs: validRefs})
	assertStatusError(t, resp, body, 400, "validation", "runtime_id")

	// Authorized resolve returns full bundles with Cache-Control: no-store.
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Refs: validRefs,
	})
	var resolved protocol.ResolveRunSkillsResponse
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || json.Unmarshal([]byte(body), &resolved) != nil {
		t.Fatalf("resolve happy path = %d cache=%q body=%s", resp.StatusCode, resp.Header.Get("Cache-Control"), body)
	}
	if len(resolved.Skills) != 3 ||
		resolved.Skills[0].ID != protocol.ChiefOfStaffSkillID || !strings.Contains(resolved.Skills[0].Content, "Baton Chief of Staff Playbook") ||
		resolved.Skills[1].ID != boundSkillID || len(resolved.Skills[1].Files) != 1 ||
		resolved.Skills[2].ID != slashSkillID {
		t.Fatalf("resolved bundles mismatch: %+v", resolved.Skills)
	}

	// Wrong runtime -> 403 forbidden.
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: secondRT.ID, Generation: secondRT.Generation, Refs: validRefs[:1],
	})
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// Stale generation -> 409 stale_generation.
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation + 1, Refs: validRefs[:1],
	})
	assertStatusError(t, resp, body, 409, "stale_generation", "")

	// Wrong workspace -> 404 not_found (other workspace runtime) or 403 forbidden (original runtime).
	resp, body = daemonRequest(t, otherF, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: otherWSRT.ID, Generation: otherWSRT.Generation, Refs: validRefs[:1],
	})
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = daemonRequest(t, otherF, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Refs: validRefs[:1],
	})
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// Other workspace's skill ID -> 404 skill_not_found.
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation,
		Refs: []protocol.ResolveRunSkillRef{{ID: otherSkillID, Source: protocol.SkillSourceWorkspace, ContentHash: strings.Repeat("a", 64)}},
	})
	assertStatusError(t, resp, body, 404, "skill_not_found", "")

	// Unknown / mismatched hash -> 409 skill_hash_mismatch.
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation,
		Refs: []protocol.ResolveRunSkillRef{{ID: boundSkillID, Source: protocol.SkillSourceWorkspace, ContentHash: strings.Repeat("f", 64)}},
	})
	assertStatusError(t, resp, body, 409, "skill_hash_mismatch", "")

	// Finished run -> 409 run_not_active.
	daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+newBundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "done",
	})
	resp, body = daemonRequest(t, f.projectFixture, f.pat, resolvePath, protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Refs: validRefs[:1],
	})
	assertStatusError(t, resp, body, 409, "run_not_active", "")

	// 4. Delegated issue-creation chat on Chief does NOT get chief built-in skill or PlatformInstructions, and cannot resolve chief skill.
	delegated := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/issues/delegate",
		fmt.Sprintf(`{"agent_id":%q,"prompt":"Create a task"}`, chief.ID), 201)
	delRunID := fieldID(t, delegated["run_id"])
	delBundle := claimByID(delRunID, newCaps)
	if delBundle.Agent.IsChiefOfStaff || delBundle.PlatformInstructions != nil {
		t.Fatalf("delegated chief run kept chief flags/instructions: %+v", delBundle.PlatformInstructions)
	}
	for _, ref := range delBundle.SkillRefs {
		if ref.ID == protocol.ChiefOfStaffSkillID {
			t.Fatalf("delegated chief run received chief built-in skill: %+v", delBundle.SkillRefs)
		}
	}
	resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+delBundle.Run.ID.String()+"/skills/resolve", protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Refs: validRefs[:1],
	})
	assertStatusError(t, resp, body, 404, "skill_not_found", "")
	daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+delBundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "done",
	})

	// 5. Ordinary worker run cannot resolve chief built-in skill.
	_, workerIssue := f.create(t, fmt.Sprintf(`{"title":"Worker task","status_key":"todo","assignee":{"type":"agent","id":%q}}`, workerID))
	var workerRunID string
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT id::text FROM runs WHERE workspace_id = $1 AND issue_id = $2", f.ws, fieldID(t, workerIssue["id"])).Scan(&workerRunID); err != nil {
		t.Fatal(err)
	}
	workerBundle := claimByID(workerRunID, newCaps)
	resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+workerBundle.Run.ID.String()+"/skills/resolve", protocol.ResolveRunSkillsRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Refs: validRefs[:1],
	})
	assertStatusError(t, resp, body, 404, "skill_not_found", "")
}
