package daemon

import (
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

func TestChatAutoModePrompts(t *testing.T) {
	for _, tc := range []struct {
		name       string
		chief      bool
		auto       bool
		visibility string
		wantMode   string
	}{
		{"chief autopilot", true, true, "private", "AUTOPILOT (AUTO)"},
		{"chief confirm first", true, false, "private", "CONFIRM FIRST"},
		{"shared chief autopilot", true, true, "workspace", "AUTOPILOT (AUTO)"},
		{"shared chief confirm first", true, false, "workspace", "CONFIRM FIRST"},
		{"shared non chief", false, true, "workspace", ""},
		{"private non chief", false, true, "private", ""},
		{"legacy private non chief", false, false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundle := &protocol.RunExecutionBundle{
				Run: protocol.RunDescriptor{Scope: "chat"},
				Agent: protocol.AgentExecutionConfig{
					IsChiefOfStaff: tc.chief,
					Instructions:   "Keep answers concise.",
				},
				Chat: &protocol.ChatExecutionSnapshot{
					Title:       "Planning",
					Visibility:  tc.visibility,
					AutoMode:    tc.auto,
					TurnSeq:     2,
					TriggerBody: "Create the project.",
				},
			}
			system := buildRunInstructions(bundle, "chat")
			if !strings.HasPrefix(system, bundle.Agent.Instructions+"\n") {
				t.Fatal("system prompt lost agent instructions")
			}
			if tc.chief {
				if !strings.Contains(system, "workspace Chief of Staff") || strings.Contains(system, "has read-only access") {
					t.Fatal("chief system prompt has incorrect workspace permissions")
				}
			} else if !strings.Contains(system, "has read-only access to Baton") || !strings.Contains(system, "propose a draft") {
				t.Fatal("non-chief system prompt lost the read-only notice")
			}
			if tc.visibility != "workspace" && !tc.chief && !strings.Contains(system, "This private chat has read-only access") {
				t.Fatal("private chat no longer has its original permission notice")
			}

			prompts := map[string]string{"system": system}
			prompts["fresh without history"] = buildRunPrompt(bundle, false)
			bundle.Chat.History = []protocol.ChatHistoryMessage{
				{TurnSeq: 1, Role: "user", AuthorName: "Ada", Body: "Plan our work."},
				{TurnSeq: 2, Role: "user", AuthorName: "Ben", Body: bundle.Chat.TriggerBody},
			}
			prompts["fresh with history"] = buildRunPrompt(bundle, false)
			prompts["resumed"] = buildRunPrompt(bundle, true)
			for name, prompt := range prompts {
				t.Run(name, func(t *testing.T) {
					if tc.wantMode == "" {
						if strings.Contains(prompt, "Execution mode:") {
							t.Fatal("non-chief prompt received workspace execution authority")
						}
					} else {
						if strings.Count(prompt, "Execution mode: "+tc.wantMode) != 1 {
							t.Fatal("execution mode is missing or duplicated")
						}
						if !strings.Contains(prompt, "Wait for explicit confirmation of the preview before creating or substantially changing an agent or squad.") {
							t.Fatal("chief prompt lost the agent and squad preview confirmation")
						}
						if tc.auto {
							for _, want := range []string{"Act directly via $BATON_CLI", "without pausing for an extra confirmation round", "never git push or open external PRs without explicit user approval"} {
								if !strings.Contains(prompt, want) {
									t.Errorf("autopilot prompt missing %q", want)
								}
							}
							if strings.Contains(prompt, "Execution mode: CONFIRM FIRST") {
								t.Fatal("autopilot prompt also requires confirmation")
							}
						} else {
							for _, want := range []string{"Before creating or mutating workspace resources", "or dispatching work", "present a concise plan and wait for the user's confirmation", "unless the user explicitly instructed you to execute immediately"} {
								if !strings.Contains(prompt, want) {
									t.Errorf("confirmation prompt missing %q", want)
								}
							}
							if strings.Contains(prompt, "Execution mode: AUTOPILOT") {
								t.Fatal("confirmation prompt also permits autopilot")
							}
						}
					}
					const sharedNotice = "This is a shared workspace topic visible to all team members; address speakers clearly and avoid echoing private secrets."
					if shared := tc.visibility == "workspace"; strings.Contains(prompt, sharedNotice) != shared {
						t.Fatal("shared workspace notice does not match chat visibility")
					}
					if tc.visibility == "workspace" && strings.Contains(prompt, "private chat") {
						t.Fatal("shared topic incorrectly described as a private chat")
					}
					if name != "system" && strings.Count(prompt, bundle.Chat.TriggerBody) != 1 {
						t.Fatal("chat prompt lost or duplicated the current message")
					}
				})
			}
			if !strings.Contains(prompts["fresh with history"], "Ada (user):\nPlan our work.") {
				t.Fatal("chat history lost speaker attribution")
			}
		})
	}
}

func TestChatAutoModeScopeAndMissingSnapshot(t *testing.T) {
	bundle := &protocol.RunExecutionBundle{
		Agent: protocol.AgentExecutionConfig{IsChiefOfStaff: true, Instructions: "Original instructions."},
		Chat:  &protocol.ChatExecutionSnapshot{Visibility: "workspace", AutoMode: true},
	}
	if got := buildRunInstructions(bundle, "issue"); !strings.HasPrefix(got, bundle.Agent.Instructions) || strings.Contains(got, "Execution mode:") {
		t.Fatalf("chat mode changed issue system prompt: %s", got)
	}
	bundle.Chat = nil
	if got := buildRunInstructions(bundle, "chat"); strings.Contains(got, "Execution mode:") || strings.Contains(got, "shared workspace topic") {
		t.Fatalf("missing chat snapshot produced mode or visibility instructions: %s", got)
	}
	if got := buildChatPrompt(bundle, false); got != "" {
		t.Fatalf("missing chat snapshot produced prompt: %s", got)
	}
}

func TestChiefChatInstructionsUseAgentName(t *testing.T) {
	bundle := &protocol.RunExecutionBundle{Agent: protocol.AgentExecutionConfig{IsChiefOfStaff: true, Name: "接力官"}}
	for _, tc := range []struct{ name, want string }{
		{"接力官", "You are the workspace Chief of Staff, named 接力官."},
		{"", "You are the workspace Chief of Staff."},
	} {
		bundle.Agent.Name = tc.name
		got := buildRunInstructions(bundle, "chat")
		if !strings.Contains(got, tc.want) || strings.Contains(got, "领航狐") {
			t.Errorf("name %q: got %q", tc.name, got)
		}
		for _, wantPart := range []string{"originator's own inbox", "batch-update issues", "originator is a workspace admin or owner", "autopilots"} {
			if !strings.Contains(got, wantPart) {
				t.Errorf("name %q: Chief chat instructions missing %q in %q", tc.name, wantPart, got)
			}
		}
	}
	bundle.Agent = protocol.AgentExecutionConfig{Instructions: "build things"}
	ordinary := buildRunInstructions(bundle, "chat")
	if !strings.HasPrefix(ordinary, "build things\n") || strings.Contains(ordinary, "Chief of Staff") || !strings.Contains(ordinary, "You can edit workspace documents") {
		t.Fatalf("ordinary chat instructions = %q", ordinary)
	}
}

func TestWorkspaceDocumentInstructionsInEveryRunScope(t *testing.T) {
	for _, scope := range []string{"chat", "issue"} {
		got := buildRunInstructions(&protocol.RunExecutionBundle{}, scope)
		for _, part := range []string{"mention://doc/<id>", "baton doc get", "baton doc edit", "baton doc update", "upgrade the Baton CLI"} {
			if !strings.Contains(got, part) {
				t.Fatalf("%s instructions missing %q", scope, part)
			}
		}
	}
}
