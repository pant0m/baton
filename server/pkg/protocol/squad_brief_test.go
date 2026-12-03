package protocol

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestFormatSquadBriefSubIssueDecompositionGuidance(t *testing.T) {
	leaderID := uuid.New()
	memberID := uuid.New()
	members := []SquadMemberSnapshot{
		{MemberType: "agent", MemberID: leaderID, Name: "Lead", Role: "Coordinator", IsLeader: true},
		{MemberType: "agent", MemberID: memberID, Name: "Builder", Role: "Backend"},
	}

	const subIssuePhrase = `"$BATON_CLI" issue create --parent <ISSUE_ID>`

	cases := []struct {
		name            string
		role            string
		mode            string
		triggerKind     string
		wantRequired    []string
		wantSubIssueDoc bool
	}{
		{
			name:            "leader_dispatch leader",
			role:            "leader",
			mode:            "leader_dispatch",
			triggerKind:     "assign",
			wantRequired:    []string{"Rules (leader_dispatch)", subIssuePhrase, "todo -> in_progress -> done", "automatically wakes you"},
			wantSubIssueDoc: true,
		},
		{
			name:            "direct_handoff leader",
			role:            "leader",
			mode:            "direct_handoff",
			triggerKind:     "assign",
			wantRequired:    []string{"Rules (direct_handoff)", subIssuePhrase, "todo -> in_progress -> done", "automatically wakes you"},
			wantSubIssueDoc: true,
		},
		{
			name:            "maker_checker leader non-review trigger",
			role:            "leader",
			mode:            "maker_checker",
			triggerKind:     "assign",
			wantRequired:    []string{"Rules (maker_checker)", subIssuePhrase, "todo -> in_progress -> done", "automatically wakes you"},
			wantSubIssueDoc: true,
		},
		{
			name:            "maker_checker leader squad_review trigger",
			role:            "leader",
			mode:            "maker_checker",
			triggerKind:     "squad_review",
			wantRequired:    []string{"Rules (maker_checker checker)"},
			wantSubIssueDoc: false,
		},
		{
			name:            "parallel_review leader default",
			role:            "leader",
			mode:            "parallel_review",
			triggerKind:     "assign",
			wantRequired:    []string{"Rules (parallel_review)"},
			wantSubIssueDoc: false,
		},
		{
			name:            "parallel_review leader synthesis",
			role:            "leader",
			mode:            "parallel_review",
			triggerKind:     "squad_synthesis",
			wantRequired:    []string{"Rules (parallel_review synthesis)"},
			wantSubIssueDoc: false,
		},
		{
			name:            "leader_dispatch member",
			role:            "member",
			mode:            "leader_dispatch",
			triggerKind:     "squad_dispatch",
			wantRequired:    []string{"Return Rule (leader_dispatch)"},
			wantSubIssueDoc: false,
		},
		{
			name:            "direct_handoff member",
			role:            "member",
			mode:            "direct_handoff",
			triggerKind:     "squad_handoff",
			wantRequired:    []string{"Handoff Rule (direct_handoff)"},
			wantSubIssueDoc: false,
		},
		{
			name:            "maker_checker member",
			role:            "member",
			mode:            "maker_checker",
			triggerKind:     "squad_dispatch",
			wantRequired:    []string{"Maker Rule (maker_checker)"},
			wantSubIssueDoc: false,
		},
		{
			name:            "parallel_review member",
			role:            "member",
			mode:            "parallel_review",
			triggerKind:     "squad_parallel",
			wantRequired:    []string{"Review Rule (parallel_review)"},
			wantSubIssueDoc: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sq := &SquadBriefingSnapshot{
				ID:            uuid.New(),
				Name:          "Platform Squad",
				Mode:          tc.mode,
				Role:          tc.role,
				LeaderAgentID: leaderID,
				Members:       members,
			}
			got := FormatSquadBrief(sq, tc.triggerKind)
			required := tc.wantRequired
			if tc.wantSubIssueDoc {
				required = append(required,
					"`--depends-on <prerequisite-sub-issue>`",
					"the `depends_on` field of `baton_create_issue`",
					"Set prerequisites at creation because assigned sub-issues without prerequisites start immediately.",
					"starts automatically once all prerequisites are done",
					"A cancelled prerequisite keeps it waiting.",
				)
			}
			for _, phrase := range required {
				if !strings.Contains(got, phrase) {
					t.Errorf("missing phrase %q in brief:\n%s", phrase, got)
				}
			}
			if strings.Contains(got, "baton_issue_create") {
				t.Error("brief contains the incorrect MCP tool name baton_issue_create")
			}
			hasSubIssue := strings.Contains(got, "Sub-Issue Decomposition:")
			if hasSubIssue != tc.wantSubIssueDoc {
				t.Errorf("hasSubIssue = %t, want %t in brief:\n%s", hasSubIssue, tc.wantSubIssueDoc, got)
			}
		})
	}
}
func TestSquadBriefPreviewsLocalSourceIntegrationForLeader(t *testing.T) {
	leader := &SquadBriefingSnapshot{Role: "leader", Mode: "leader_dispatch"}
	if got := FormatSquadBrief(leader, "children_completed"); !strings.Contains(got, "Baton merges finished sub-issues for you") {
		t.Fatal(got)
	}
	leader.Role = "member"
	if got := FormatSquadBrief(leader, "mention"); strings.Contains(got, "merges finished sub-issues for you") {
		t.Fatal(got)
	}
}

func TestFormatSquadBriefExplainsMentionRunAndOpenSubIssueRule(t *testing.T) {
	sq := &SquadBriefingSnapshot{
		ID:   uuid.New(),
		Name: "Platform Squad",
		Mode: "leader_dispatch",
		Role: "leader",
	}
	got := FormatSquadBrief(sq, "assign")
	for _, want := range []string{
		"an @-mention in any comment starts a run for that member on this issue",
		"a member who has an open sub-issue is not started again by a mention here, so talk to them on their sub-issue",
		"refer to members by name without the mention token when you only want to name them",
		"@mention a workspace member assigned to the sub-issue to reach them",
	} {
		if !strings.Contains(strings.ToLower(got), want) {
			t.Errorf("missing %q in leader squad brief:\n%s", want, got)
		}
	}
}
