package daemon

import (
	_ "embed"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

//go:embed skills/baton-chief-of-staff/SKILL.md
var chiefOfStaffSkillContent string

// chiefOfStaffSkillID is a deterministic identifier for the built-in Chief of
// Staff platform skill so deduplication by skill ID is stable across runs.
var chiefOfStaffSkillID = uuid.MustParse("00000000-0000-4000-8000-00000000c051")

func chiefOfStaffPlatformSkill() protocol.SkillBundle {
	return protocol.SkillBundle{
		ID:          chiefOfStaffSkillID,
		Name:        "baton-chief-of-staff",
		Description: "Built-in Baton workflow for the Chief of Staff (接力官) to inspect runtimes, scaffold projects/agents/squads, and verify setups safely.",
		Content:     chiefOfStaffSkillContent,
	}
}

// collectRunSkills assembles the deduplicated list of skills to inject for a run:
// 1. Built-in Chief of Staff platform skill (prepended when Agent.IsChiefOfStaff is true).
// 2. Skills attached to the run bundle.
// 3. Chat.RequestedSkill when explicitly requested on a chat turn.
func collectRunSkills(bundle *protocol.RunExecutionBundle) []protocol.SkillBundle {
	if bundle == nil {
		return nil
	}
	var out []protocol.SkillBundle
	seen := make(map[uuid.UUID]bool)
	add := func(skill protocol.SkillBundle) {
		if skill.ID != uuid.Nil {
			if seen[skill.ID] {
				return
			}
			seen[skill.ID] = true
		}
		out = append(out, skill)
	}
	if bundle.Agent.IsChiefOfStaff {
		add(chiefOfStaffPlatformSkill())
	}
	for _, skill := range bundle.Skills {
		add(skill)
	}
	if bundle.Chat != nil && bundle.Chat.RequestedSkill != nil {
		add(*bundle.Chat.RequestedSkill)
	}
	return out
}
