package cliproc

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func draftRequestLine(t *testing.T, prompt string) (protocol.GenerateAgentRequest, map[string]json.RawMessage) {
	t.Helper()
	line := prompt[strings.LastIndex(prompt, "\n")+1:]
	var req protocol.GenerateAgentRequest
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		t.Fatalf("last prompt line is not the JSON request: %v", err)
	}
	if err := json.Unmarshal([]byte(line), &keys); err != nil {
		t.Fatal(err)
	}
	return req, keys
}

func TestDraftPromptCarriesConversationAndModels(t *testing.T) {
	t.Parallel()
	var history []protocol.AgentBuilderTurn
	for i := range MaxDraftHistory + 3 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		history = append(history, protocol.AgentBuilderTurn{Role: role, Text: fmt.Sprintf("turn %d\nline two", i)})
	}
	models := make([]string, MaxDraftModels+5)
	for i := range models {
		models[i] = fmt.Sprintf("provider/model-%03d", i)
	}
	current := &protocol.AgentDraft{
		Name: "Reviewer", Instructions: "Read the diff", SuggestedSkillIDs: []uuid.UUID{},
		Model: "provider/model-001", Visibility: "private",
		ConversationStarters: []protocol.AgentConversationStarter{{Label: "Review", Prompt: "Review the open pull request"}},
	}
	prompt, err := DraftPrompt(agent.GenerateOptions{
		Prompt: "Add a release checklist", CurrentDraft: current, History: history, AvailableModels: models,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Update the Baton agent in current_draft",
		"history holds the earlier messages of this conversation",
		"suggested_skill_ids, conversation_starters, model, visibility, and reply",
		"Never invent a model ID",
		"Never put secrets, tokens, or environment variable values in any field",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	req, _ := draftRequestLine(t, prompt)
	if len(req.History) != MaxDraftHistory || req.History[0].Text != "turn 3\nline two" || req.History[MaxDraftHistory-1].Text != "turn 14\nline two" {
		t.Fatalf("history was not cut to the latest turns: %+v", req.History)
	}
	if len(req.AvailableModels) != MaxDraftModels || req.AvailableModels[0] != "provider/model-000" {
		t.Fatalf("models were not bounded: %d", len(req.AvailableModels))
	}
	if !reflect.DeepEqual(req.CurrentDraft, current) {
		t.Fatalf("current draft changed: %+v", req.CurrentDraft)
	}
}

func TestDraftPromptKeepsTheFirstRequestShape(t *testing.T) {
	t.Parallel()
	prompt, err := DraftPrompt(agent.GenerateOptions{Prompt: "Triage issues"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Create a Baton agent definition") || strings.Contains(prompt, "history holds") ||
		strings.Contains(prompt, "current_draft") {
		t.Fatalf("unexpected first-draft prompt:\n%s", prompt)
	}
	_, keys := draftRequestLine(t, prompt)
	for _, key := range []string{"history", "available_models", "current_draft"} {
		if _, ok := keys[key]; ok {
			t.Fatalf("first draft request carries %q", key)
		}
	}
}

func TestParseDraftReadsOptionalFields(t *testing.T) {
	t.Parallel()
	skill := uuid.New()
	draft, err := ParseDraft("Test", "```json\n"+`{"name":"Reviewer","description":"Reviews","instructions":"Read the diff",
		"suggested_skill_ids":["`+skill.String()+`"],"model":"provider/model","visibility":"private",
		"conversation_starters":[{"label":"Review","prompt":"Review the open pull request"}],
		"reply":"Drafted a reviewer."}`+"\n```")
	if err != nil {
		t.Fatal(err)
	}
	want := protocol.GenerateAgentResponse{
		Name: "Reviewer", Description: "Reviews", Instructions: "Read the diff", SuggestedSkillIDs: []uuid.UUID{skill},
		Model: "provider/model", Visibility: "private", Reply: "Drafted a reviewer.",
		ConversationStarters: []protocol.AgentConversationStarter{{Label: "Review", Prompt: "Review the open pull request"}},
	}
	if !reflect.DeepEqual(draft, want) {
		t.Fatalf("draft = %+v", draft)
	}
}

func TestParseDraftDropsMalformedOptionalFields(t *testing.T) {
	t.Parallel()
	draft, err := ParseDraft("Test", `{"name":"Reviewer","description":"Reviews","instructions":"Read the diff",
		"suggested_skill_ids":[],"model":5,"visibility":["private"],"reply":{"text":"hi"},
		"conversation_starters":[{"label":"Review","prompt":"Review it"},"bad",{"label":3,"prompt":"x"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Model != "" || draft.Visibility != "" || draft.Reply != "" ||
		!reflect.DeepEqual(draft.ConversationStarters, []protocol.AgentConversationStarter{{Label: "Review", Prompt: "Review it"}}) {
		t.Fatalf("malformed optional fields leaked: %+v", draft)
	}
	older, err := ParseDraft("Test", `{"name":"A","description":"D","instructions":"I","suggested_skill_ids":[]}`)
	if err != nil || older.Reply != "" || older.Model != "" || older.ConversationStarters != nil {
		t.Fatalf("a draft without optional fields = %+v, %v", older, err)
	}
	for _, text := range []string{
		`{"description":"D","instructions":"I","suggested_skill_ids":[]}`,
		`{"name":"A","description":"D","instructions":"I"}`,
		`{"name":"A","description":"D","instructions":"I","suggested_skill_ids":["not-a-uuid"]}`,
	} {
		if _, err := ParseDraft("Test", text); err == nil {
			t.Fatalf("accepted an incomplete draft: %s", text)
		}
	}
}
