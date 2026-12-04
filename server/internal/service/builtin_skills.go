package service

import (
	"embed"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

//go:embed builtin_skills
var builtinSkillsFS embed.FS

const builtinSkillsRoot = "builtin_skills"

var (
	builtinSkillIDNamespace = uuid.MustParse("00000000-0000-4000-8000-00000000b500")
	builtinSkillChiefOnly   = map[string]bool{
		protocol.ChiefOfStaffSkillName: true,
	}

	builtinSkillsOnce sync.Once
	cachedBuiltins    []embeddedBuiltinSkill
)

type embeddedBuiltinSkill struct {
	chiefOnly bool
	bundle    protocol.SkillBundle
}

func builtinSkillID(name string) uuid.UUID {
	if name == protocol.ChiefOfStaffSkillName {
		return protocol.ChiefOfStaffSkillID
	}
	return uuid.NewSHA1(builtinSkillIDNamespace, []byte(name))
}

func loadEmbeddedBuiltinSkills() []embeddedBuiltinSkill {
	builtinSkillsOnce.Do(func() {
		entries, err := fs.ReadDir(builtinSkillsFS, builtinSkillsRoot)
		if err != nil {
			return
		}
		var loaded []embeddedBuiltinSkill
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dirName := entry.Name()
			dir := path.Join(builtinSkillsRoot, dirName)
			raw, err := fs.ReadFile(builtinSkillsFS, path.Join(dir, "SKILL.md"))
			if err != nil {
				continue
			}
			content := string(raw)
			name := dirName
			description := ""
			if meta, parseErr := parseSkillFrontmatter(content); parseErr == nil {
				if trimmed := strings.TrimSpace(meta.name); trimmed != "" {
					name = trimmed
				}
				description = strings.TrimSpace(meta.description)
			}
			files := []protocol.SkillFileBundle{}
			_ = fs.WalkDir(builtinSkillsFS, dir, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil || d.IsDir() {
					return walkErr
				}
				rel := strings.TrimPrefix(p, dir+"/")
				if rel == "SKILL.md" {
					return nil
				}
				data, readErr := fs.ReadFile(builtinSkillsFS, p)
				if readErr != nil {
					return nil
				}
				files = append(files, protocol.SkillFileBundle{RelPath: rel, Content: string(data)})
				return nil
			})
			slices.SortFunc(files, func(a, b protocol.SkillFileBundle) int {
				return strings.Compare(a.RelPath, b.RelPath)
			})
			bundle := stampSkillBundle(protocol.SkillBundle{
				ID:          builtinSkillID(name),
				Name:        name,
				Description: description,
				Content:     content,
				Files:       files,
				Source:      protocol.SkillSourceBuiltin,
			})
			loaded = append(loaded, embeddedBuiltinSkill{
				chiefOnly: builtinSkillChiefOnly[name],
				bundle:    bundle,
			})
		}
		slices.SortFunc(loaded, func(a, b embeddedBuiltinSkill) int {
			if a.bundle.Name == protocol.ChiefOfStaffSkillName && b.bundle.Name != protocol.ChiefOfStaffSkillName {
				return -1
			}
			if b.bundle.Name == protocol.ChiefOfStaffSkillName && a.bundle.Name != protocol.ChiefOfStaffSkillName {
				return 1
			}
			return strings.Compare(a.bundle.Name, b.bundle.Name)
		})
		cachedBuiltins = loaded
	})
	return cachedBuiltins
}

func cloneSkillBundle(in protocol.SkillBundle) protocol.SkillBundle {
	out := in
	if len(in.Files) > 0 {
		out.Files = slices.Clone(in.Files)
	} else {
		out.Files = []protocol.SkillFileBundle{}
	}
	return out
}

func stampSkillBundle(in protocol.SkillBundle) protocol.SkillBundle {
	out := cloneSkillBundle(in)
	if out.Source == "" {
		out.Source = protocol.SkillSourceWorkspace
	}
	out.ContentHash = protocol.SkillBundleHash(out)
	out.SizeBytes = protocol.SkillBundleSizeBytes(out)
	return out
}

// BuiltinSkillsForRun returns server-owned built-in skills eligible for a run,
// versioned by deterministic content hash.
func BuiltinSkillsForRun(isChiefOfStaff bool) []protocol.SkillBundle {
	loaded := loadEmbeddedBuiltinSkills()
	var out []protocol.SkillBundle
	for _, item := range loaded {
		if item.chiefOnly && !isChiefOfStaff {
			continue
		}
		out = append(out, cloneSkillBundle(item.bundle))
	}
	return out
}

func assembleRunSkills(isChiefOfStaff bool, workspaceSkills []protocol.SkillBundle) []protocol.SkillBundle {
	builtins := BuiltinSkillsForRun(isChiefOfStaff)
	out := make([]protocol.SkillBundle, 0, len(builtins)+len(workspaceSkills))
	seen := make(map[uuid.UUID]bool, len(builtins)+len(workspaceSkills))
	add := func(skill protocol.SkillBundle) {
		stamped := stampSkillBundle(skill)
		if stamped.ID != uuid.Nil {
			if seen[stamped.ID] {
				return
			}
			seen[stamped.ID] = true
		}
		out = append(out, stamped)
	}
	for _, skill := range builtins {
		add(skill)
	}
	for _, skill := range workspaceSkills {
		add(skill)
	}
	return out
}
