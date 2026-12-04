package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestChiefOfStaffPlatformSkillContentAndFrontmatter(t *testing.T) {
	skill := chiefOfStaffPlatformSkill()
	if skill.ID != chiefOfStaffSkillID || skill.Name != "baton-chief-of-staff" {
		t.Fatalf("unexpected platform skill metadata: %+v", skill)
	}
	if strings.Contains(skill.Content, "领航狐") || strings.Contains(skill.Description, "领航狐") {
		t.Fatal("platform skill contains a fixed agent name")
	}
	for _, want := range []string{
		`Chief of Staff`,
		`"$BATON_CLI" runtime list --output json`,
		`"$BATON_CLI" project create`,
		`"$BATON_CLI" project resource add`,
		`"$BATON_CLI" agent create`,
		`"$BATON_CLI" skill list --output json`,
		`baton_update_issue`,
		`--steer`,
		`--summary`,
		`review-decided`,
		`inline review card`,
		`wakeup's creation time`,
		`Do not post an acceptance comment`,
		`all other pending wakeups in this chat`,
		`baton_wakeup_cancel`,
		`"$BATON_CLI" squad create`,
		`leader_dispatch`,
		`direct_handoff`,
		`parallel_review`,
		`maker_checker`,
		`"$BATON_CLI" issue create`,
		`"$BATON_CLI" issue get`,
		`mention://project/`,
		`mention://issue/`,
		`mention://agent/`,
		`mention://squad/`,
		`Member timezone`,
		`git push`,
	} {
		if !strings.Contains(skill.Content, want) {
			t.Errorf("chief-of-staff SKILL.md missing %q", want)
		}
	}

	// Verify skillDocument accepts and preserves the embedded SKILL.md canonical frontmatter cleanly.
	doc, err := skillDocument(skill, skill.Name)
	if err != nil {
		t.Fatalf("skillDocument failed on chief-of-staff skill: %v", err)
	}
	if !strings.HasPrefix(doc, "---\n") || !strings.Contains(doc, "name: baton-chief-of-staff") {
		t.Fatalf("unexpected rendered skill doc:\n%s", doc)
	}
}

func TestCollectRunSkillsPrependsChiefOfStaffAndDeduplicatesRequestedSkill(t *testing.T) {
	skillA := protocol.SkillBundle{ID: uuid.New(), Name: "skill-a", Description: "A", Content: "---\nname: skill-a\ndescription: A\n---\nBody A"}
	skillB := protocol.SkillBundle{ID: uuid.New(), Name: "skill-b", Description: "B", Content: "---\nname: skill-b\ndescription: B\n---\nBody B"}

	// Regular agent without requested skill keeps attached skills only.
	regular := collectRunSkills(&protocol.RunExecutionBundle{
		Agent:  protocol.AgentExecutionConfig{IsChiefOfStaff: false},
		Skills: []protocol.SkillBundle{skillA},
	})
	if len(regular) != 1 || regular[0].ID != skillA.ID {
		t.Fatalf("regular skills = %+v, want [skill-a]", regular)
	}

	// Chief of Staff prepends platform skill and appends unique RequestedSkill.
	cosBundle := &protocol.RunExecutionBundle{
		Agent:  protocol.AgentExecutionConfig{IsChiefOfStaff: true},
		Skills: []protocol.SkillBundle{skillA, chiefOfStaffPlatformSkill()},
		Chat: &protocol.ChatExecutionSnapshot{
			RequestedSkill: &skillB,
		},
	}
	got := collectRunSkills(cosBundle)
	if len(got) != 3 {
		t.Fatalf("expected 3 deduplicated skills, got %d: %+v", len(got), got)
	}
	if got[0].ID != chiefOfStaffSkillID || got[1].ID != skillA.ID || got[2].ID != skillB.ID {
		t.Fatalf("unexpected skill order: [%s, %s, %s]", got[0].Name, got[1].Name, got[2].Name)
	}

	// RequestedSkill matching an already-attached skill is deduplicated by ID.
	dupBundle := &protocol.RunExecutionBundle{
		Agent:  protocol.AgentExecutionConfig{IsChiefOfStaff: false},
		Skills: []protocol.SkillBundle{skillA},
		Chat: &protocol.ChatExecutionSnapshot{
			RequestedSkill: &skillA,
		},
	}
	dedup := collectRunSkills(dupBundle)
	if len(dedup) != 1 || dedup[0].ID != skillA.ID {
		t.Fatalf("expected deduplicated [skill-a], got %+v", dedup)
	}

	// Verify SkillManager.inject stages collected skills onto disk cleanly.
	workDir := t.TempDir()
	root, err := os.OpenRoot(workDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	mgr := SkillManager{DataDir: t.TempDir()}
	runID := uuid.New()
	staged, err := mgr.inject(t.Context(), runID, root, got)
	if err != nil {
		t.Fatalf("SkillManager.inject failed: %v", err)
	}
	if len(staged) != 3 {
		t.Fatalf("expected 3 staged skills, got %d: %+v", len(staged), staged)
	}
	if staged[0].Name != "baton-chief-of-staff" || staged[0].Source != "platform" {
		t.Fatalf("unexpected staged chief-of-staff metadata: %+v", staged[0])
	}
	data, err := os.ReadFile(filepath.Join(staged[0].DirPath, "SKILL.md"))
	if err != nil {
		t.Fatalf("read staged chief-of-staff SKILL.md: %v", err)
	}
	if !strings.Contains(string(data), "Chief of Staff") {
		t.Fatalf("staged chief-of-staff SKILL.md missing expected content")
	}
}
