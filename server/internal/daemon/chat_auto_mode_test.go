package daemon

import (
	"strings"
	"testing"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestChatPlatformInstructionsAndModePrompts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		chief      bool
		platform   *protocol.PlatformInstructions
		visibility string
		wantMode   string
	}{
		{
			name:  "chief autopilot from server",
			chief: true,
			platform: &protocol.PlatformInstructions{
				SystemSection:   "You are the workspace Chief of Staff, named 接力官. In this private chat, follow the bundled baton-chief-of-staff skill.",
				ChatModeSection: "Execution mode: AUTOPILOT (AUTO). Act directly via $BATON_CLI.\nWait for explicit confirmation of the preview before creating or substantially changing an agent or squad.",
			},
			visibility: "private",
			wantMode:   "AUTOPILOT (AUTO)",
		},
		{
			name:  "chief confirm first from server",
			chief: true,
			platform: &protocol.PlatformInstructions{
				SystemSection:   "You are the workspace Chief of Staff, named 接力官. In this shared workspace topic, follow the bundled baton-chief-of-staff skill.",
				ChatModeSection: "Execution mode: CONFIRM FIRST. Present a concise plan.\nWait for explicit confirmation of the preview before creating or substantially changing an agent or squad.",
			},
			visibility: "workspace",
			wantMode:   "CONFIRM FIRST",
		},
		{
			name:       "new daemon old server chief without platform instructions",
			chief:      true,
			platform:   nil,
			visibility: "private",
			wantMode:   "",
		},
		{
			name:       "shared non chief",
			chief:      false,
			platform:   nil,
			visibility: "workspace",
			wantMode:   "",
		},
		{
			name:       "private non chief",
			chief:      false,
			platform:   nil,
			visibility: "private",
			wantMode:   "",
		},
		{
			name:       "legacy private non chief",
			chief:      false,
			platform:   nil,
			visibility: "",
			wantMode:   "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundle := &protocol.RunExecutionBundle{
				Run: protocol.RunDescriptor{Scope: "chat"},
				Agent: protocol.AgentExecutionConfig{
					IsChiefOfStaff: tc.chief,
					Instructions:   "Keep answers concise.",
				},
				PlatformInstructions: tc.platform,
				Chat: &protocol.ChatExecutionSnapshot{
					Title:       "Planning",
					Visibility:  tc.visibility,
					TurnSeq:     2,
					TriggerBody: "Create the project.",
				},
			}
			system := buildRunInstructions(bundle, "chat")
			if !strings.HasPrefix(system, bundle.Agent.Instructions+"\n") {
				t.Fatal("system prompt lost agent instructions")
			}
			if tc.platform != nil {
				if strings.Count(system, tc.platform.SystemSection) != 1 {
					t.Fatalf("platform SystemSection missing or duplicated in system prompt:\n%s", system)
				}
				if strings.Contains(system, "has read-only access") {
					t.Fatal("chief system prompt incorrectly includes read-only notice")
				}
			} else if tc.chief {
				// New daemon + old server: no hard-coded chief fallback, and must NOT falsely tell Chief it is read-only.
				if strings.Contains(system, "has read-only access") || strings.Contains(system, "Follow the bundled baton-chief-of-staff skill") {
					t.Fatalf("old-server chief prompt had read-only or dangling skill pointer:\n%s", system)
				}
			} else {
				if !strings.Contains(system, "has read-only access to Baton") || !strings.Contains(system, "propose a draft") {
					t.Fatal("non-chief system prompt lost the read-only notice")
				}
				if tc.visibility != "workspace" && !strings.Contains(system, "This private chat has read-only access") {
					t.Fatal("private chat no longer has its original permission notice")
				}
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
							t.Fatalf("unexpected Execution mode in %s prompt:\n%s", name, prompt)
						}
					} else {
						if strings.Count(prompt, "Execution mode: "+tc.wantMode) != 1 {
							t.Fatalf("execution mode missing or duplicated in %s prompt:\n%s", name, prompt)
						}
						if strings.Count(prompt, "Wait for explicit confirmation of the preview before creating or substantially changing an agent or squad.") != 1 {
							t.Fatalf("preview confirmation missing or duplicated in %s prompt:\n%s", name, prompt)
						}
					}
					const sharedNotice = "This is a shared workspace topic visible to all team members; address speakers clearly and avoid echoing private secrets."
					if shared := tc.visibility == "workspace"; strings.Contains(prompt, sharedNotice) != shared {
						t.Fatal("shared workspace notice does not match chat visibility")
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

func TestChatModeScopeAndMissingSnapshot(t *testing.T) {
	t.Parallel()
	bundle := &protocol.RunExecutionBundle{
		Agent: protocol.AgentExecutionConfig{IsChiefOfStaff: true, Instructions: "Original instructions."},
		PlatformInstructions: &protocol.PlatformInstructions{
			ChatModeSection: "Execution mode: AUTOPILOT (AUTO).",
		},
		Chat: &protocol.ChatExecutionSnapshot{Visibility: "workspace", AutoMode: true},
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

func TestChatPromptRendersRequestedSkillRef(t *testing.T) {
	t.Parallel()
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "chat"},
		Chat: &protocol.ChatExecutionSnapshot{
			ID:          uuid.New(),
			TurnSeq:     1,
			TriggerBody: "Help plan this release.",
			RequestedSkillRef: &protocol.SkillRef{
				ID:          uuid.New(),
				Name:        "brainstorming",
				Source:      protocol.SkillSourceWorkspace,
				ContentHash: strings.Repeat("a", 64),
				SizeBytes:   100,
			},
		},
	}
	for _, resumed := range []bool{false, true} {
		bundle.Chat.SessionSynced = resumed
		got := buildRunPrompt(bundle, resumed)
		if !strings.Contains(got, "## Requested Skill\nUse skill \"brainstorming\" for this turn.") {
			t.Fatalf("resumed=%t prompt missing RequestedSkillRef section:\n%s", resumed, got)
		}
	}
}

func TestWorkspaceDocumentInstructionsInEveryRunScope(t *testing.T) {
	t.Parallel()
	for _, scope := range []string{"chat", "issue"} {
		got := buildRunInstructions(&protocol.RunExecutionBundle{}, scope)
		for _, part := range []string{"mention://doc/<id>", "baton doc get", "baton doc edit", "baton doc update", "upgrade the Baton CLI"} {
			if !strings.Contains(got, part) {
				t.Fatalf("%s instructions missing %q", scope, part)
			}
		}
	}
}
