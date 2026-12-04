package daemon

import (
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func stagedSkillSource(source string, id uuid.UUID) string {
	if source == protocol.SkillSourceBuiltin || id == protocol.ChiefOfStaffSkillID {
		return "platform"
	}
	return "bundle"
}

func hasRunSkillRefs(bundle *protocol.RunExecutionBundle) bool {
	if bundle == nil {
		return false
	}
	return len(bundle.SkillRefs) > 0 || (bundle.Chat != nil && bundle.Chat.RequestedSkillRef != nil)
}

func claimHasBuiltinChiefSkill(bundle *protocol.RunExecutionBundle) bool {
	if bundle == nil {
		return false
	}
	for _, ref := range bundle.SkillRefs {
		if ref.ID == protocol.ChiefOfStaffSkillID || ref.Source == protocol.SkillSourceBuiltin {
			return true
		}
	}
	for _, skill := range bundle.Skills {
		if skill.ID == protocol.ChiefOfStaffSkillID || skill.Source == protocol.SkillSourceBuiltin {
			return true
		}
	}
	if bundle.Chat != nil {
		if ref := bundle.Chat.RequestedSkillRef; ref != nil && (ref.ID == protocol.ChiefOfStaffSkillID || ref.Source == protocol.SkillSourceBuiltin) {
			return true
		}
		if skill := bundle.Chat.RequestedSkill; skill != nil && (skill.ID == protocol.ChiefOfStaffSkillID || skill.Source == protocol.SkillSourceBuiltin) {
			return true
		}
	}
	return false
}

// collectRunSkills assembles the deduplicated list of inline skills to inject
// for a run: server-delivered bundle skills followed by Chat.RequestedSkill.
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
	for _, skill := range bundle.Skills {
		add(skill)
	}
	if bundle.Chat != nil && bundle.Chat.RequestedSkill != nil {
		add(*bundle.Chat.RequestedSkill)
	}
	return out
}

// collectRunSkillRefs assembles the deduplicated list of skill references from
// a slim skill-bundles-v1 claim: bundle.SkillRefs followed by Chat.RequestedSkillRef.
func collectRunSkillRefs(bundle *protocol.RunExecutionBundle) []protocol.SkillRef {
	if bundle == nil {
		return nil
	}
	var out []protocol.SkillRef
	seen := make(map[uuid.UUID]bool)
	add := func(ref protocol.SkillRef) {
		if ref.ID != uuid.Nil {
			if seen[ref.ID] {
				return
			}
			seen[ref.ID] = true
		}
		out = append(out, ref)
	}
	for _, ref := range bundle.SkillRefs {
		add(ref)
	}
	if bundle.Chat != nil && bundle.Chat.RequestedSkillRef != nil {
		add(*bundle.Chat.RequestedSkillRef)
	}
	return out
}
