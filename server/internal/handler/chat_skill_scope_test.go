package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestChatSkillSelectionCannotComeFromRunTokensWakeupsOrIssueText(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Planner","runtime_id":%q}`, rt.ID))
	collaborationFields(t, f.projectFixture, http.MethodPost, "/api/skills", `{"name":"brainstorming","description":"Plan a project","content":"Ask one question per turn."}`, 201)
	created := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agent), 201)
	path := "/api/chats/" + fieldID(t, nestedFields(t, created["chat"])["id"])
	claim := func() protocol.RunExecutionBundle {
		t.Helper()
		res, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		var bundle protocol.RunExecutionBundle
		if res.StatusCode != 200 || json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" {
			t.Fatalf("claim run: HTTP %d", res.StatusCode)
		}
		return bundle
	}
	finish := func(run protocol.RunExecutionBundle) {
		t.Helper()
		res, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+run.Run.ID.String()+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "The literal command is /brainstorming",
		})
		if res.StatusCode != 200 {
			t.Fatalf("finish run: HTTP %d %s", res.StatusCode, body)
		}
	}
	const selected = `{"body":"Help plan the rollout","skill_slug":"brainstorming"}`
	collaborationFields(t, f.projectFixture, http.MethodPost, path+"/messages", selected, 201)
	memberTurn := claim()
	res, body := f.bearer(t, memberTurn.RunToken, http.MethodPost, path+"/messages", selected)
	assertStatusError(t, res, body, 403, "forbidden", "")
	finish(memberTurn)

	fireAt := f.server.Clock.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	collaborationFields(t, f.projectFixture, http.MethodPost, path+"/wakeups", fmt.Sprintf(`{"fire_at":%q,"prompt":"/brainstorming"}`, fireAt), 201)
	service.NewWakeupService(f.server.Pool, db.New(f.server.Pool), nil, f.server.Clock.Now, nil).RunDueOnce(t.Context())
	wakeup := claim()
	if wakeup.Run.TriggerKind != "wakeup" || wakeup.Chat == nil || !strings.Contains(wakeup.Chat.TriggerBody, "/brainstorming") || wakeup.Chat.RequestedSkill != nil || len(wakeup.Skills) != 0 {
		t.Fatal("wakeup with literal skill text must not request or mount the skill")
	}
	finish(wakeup)

	f.create(t, fmt.Sprintf(`{"title":"Rollout issue","description":"/brainstorming","assignee":{"type":"agent","id":%q}}`, agent))
	issue := claim()
	if issue.Issue.Description != "/brainstorming" || issue.Chat != nil || len(issue.Skills) != 0 {
		t.Fatal("issue with literal skill text must not request or mount the skill")
	}
}
