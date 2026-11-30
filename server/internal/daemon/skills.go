package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

const skillBase = ".pi/skills"

var repoSkillRoots = []string{skillBase, ".agents/skills", ".claude/skills"}

type SkillManager struct{ DataDir string }

type skillManifest struct {
	RunID      uuid.UUID `json:"run_id"`
	WorkDir    string    `json:"work_dir"`
	Dirs       []string  `json:"dirs"`
	Files      []string  `json:"files"`
	OwnedRoots []string  `json:"owned_roots"`
}

func (m SkillManager) inject(ctx context.Context, runID uuid.UUID, root *os.Root, skills []protocol.SkillBundle) (_ []string, err error) {
	excluded, err := m.legacySkillRoots(ctx, root)
	if err != nil {
		return nil, err
	}
	paths, names, err := repoSkills(ctx, root, excluded)
	if err != nil || len(skills) == 0 {
		return paths, err
	}
	staging, err := m.openStaging(true)
	if err != nil {
		return nil, err
	}
	defer staging.Close()
	run := runID.String()
	if err := staging.Mkdir(run, 0700); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, staging.RemoveAll(run))
		}
	}()
	private, err := openDirectoryTree(staging, run)
	if err != nil {
		return nil, err
	}
	defer private.Close()

	for i, skill := range skills {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := fmt.Sprintf("baton-%s-%d-%s", uuid.NewString()[:8], i, skillSlug(skill.Name))
		for names[name] {
			name += "-x"
		}
		names[name] = true
		doc, err := skillDocument(skill, name)
		if err != nil {
			return nil, err
		}
		if err := private.Mkdir(name, 0700); err != nil {
			return nil, err
		}
		files := append([]protocol.SkillFileBundle{{RelPath: "SKILL.md", Content: doc}}, skill.Files...)
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !fs.ValidPath(file.RelPath) || file.RelPath == "." || strings.ContainsAny(file.RelPath, "\\\x00") {
				return nil, errors.New("invalid skill file path")
			}
			target := path.Join(name, file.RelPath)
			if err := private.MkdirAll(path.Dir(target), 0700); err != nil {
				return nil, err
			}
			f, err := private.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return nil, err
			}
			_, err = io.WriteString(f, file.Content)
			if err := errors.Join(err, f.Close()); err != nil {
				return nil, err
			}
		}
		paths = append(paths, filepath.Join(private.Name(), name))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return paths, nil
}

func (m SkillManager) openStaging(create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(m.DataDir, 0700); err != nil {
			return nil, err
		}
	}
	data, err := os.OpenRoot(m.DataDir)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	if create {
		if err := data.Mkdir("run-skills", 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	return openDirectoryTree(data, "run-skills")
}
func checkDirs(root *os.Root, rel string) error {
	if rel == "." {
		return nil
	}
	if err := checkDirs(root, path.Dir(rel)); err != nil {
		return err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a real directory at %s", rel)
	}
	return nil
}

// Open each component without following symlinks, including the scan root itself.
func openDirectoryTree(parent *os.Root, rel string) (*os.Root, error) {
	root, err := parent.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return root, nil
	}
	for _, component := range strings.Split(filepath.ToSlash(rel), "/") {
		f, err := root.OpenFile(component, os.O_RDONLY|noFollowDirectoryFlags, 0)
		if err != nil {
			root.Close()
			return nil, err
		}
		info, statErr := f.Stat()
		next, err := root.OpenRoot(component)
		entry, entryErr := root.Lstat(component)
		root.Close()
		f.Close()
		if err != nil {
			return nil, err
		}
		current, currentErr := next.Stat(".")
		if statErr != nil || currentErr != nil || entryErr != nil || !os.SameFile(info, current) || !os.SameFile(info, entry) {
			next.Close()
			return nil, errors.New("directory changed while opening")
		}
		root = next
	}
	return root, nil
}

func repoSkills(ctx context.Context, root *os.Root, excluded map[string]bool) ([]string, map[string]bool, error) {
	names := make(map[string]bool)
	seen := make(map[string]bool)
	var paths []string
	for _, base := range repoSkillRoots {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		var rootExcluded map[string]bool
		if base == skillBase {
			rootExcluded = excluded
		}
		if err := scanRepoSkillRoot(ctx, root, base, rootExcluded, names, seen, &paths); err != nil {
			return nil, nil, err
		}
	}
	return paths, names, nil
}

func scanRepoSkillRoot(ctx context.Context, root *os.Root, base string, excluded, names, seen map[string]bool, paths *[]string) error {
	if err := checkDirs(root, base); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	skills, err := openDirectoryTree(root, base)
	if err != nil {
		return err
	}
	defer skills.Close()
	add := func(rel, skillPath string) {
		data, err := readSkillFile(skills, rel, 1<<20)
		if err != nil {
			return
		}
		meta, _, err := parseSkillDocument(data)
		description, _ := meta["description"].(string)
		if err != nil || strings.TrimSpace(description) == "" {
			return
		}
		name, _ := meta["name"].(string)
		if name == "" {
			name = filepath.Base(filepath.Join(skills.Name(), filepath.FromSlash(path.Dir(rel))))
		}
		key := strings.ToLower(strings.TrimSpace(name))
		if seen[key] {
			return
		}
		seen[key] = true
		names[name] = true
		*paths = append(*paths, filepath.Join(skills.Name(), filepath.FromSlash(skillPath)))
	}
	var scan func(string, []skillIgnoreRule) error
	scan = func(dir string, inherited []skillIgnoreRule) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rules, err := loadSkillIgnoreRules(ctx, skills, dir, inherited)
		if err != nil {
			return err
		}
		entries, err := fs.ReadDir(skills.FS(), dir)
		if err != nil {
			return err
		}
		doc := path.Join(dir, "SKILL.md")
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Name() == "SKILL.md" && entry.Type().IsRegular() && !ignoredSkillPath(rules, doc, false) {
				add(doc, dir)
				return ctx.Err()
			}
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			rel := path.Join(dir, name)
			if strings.HasPrefix(name, ".") || name == "node_modules" || excluded[rel] ||
				ignoredSkillPath(rules, rel, entry.IsDir()) {
				continue
			}
			if entry.IsDir() {
				if err := scan(rel, rules); err != nil {
					return err
				}
			} else if dir == "." && entry.Type().IsRegular() && strings.HasSuffix(name, ".md") {
				add(rel, rel)
			}
		}
		return ctx.Err()
	}
	return scan(".", nil)
}

func readSkillFile(root *os.Root, rel string, limit int64) (string, error) {
	if err := checkDirs(root, path.Dir(rel)); err != nil {
		return "", err
	}
	file, err := root.OpenFile(rel, os.O_RDONLY|noFollowNonblockFlags, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", errors.New("invalid skill file")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return "", errors.New("skill file exceeds size limit")
	}
	return string(data), err
}

var yamlCoreNumber = regexp.MustCompile(`^([+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?|0o[0-7]+|0x[0-9a-fA-F]+)$`)

func normalizeYAMLCore(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.Style == 0 {
		switch node.ShortTag() {
		case "!!timestamp":
			node.Tag = "!!str"
		case "!!int", "!!float":
			switch strings.ToLower(node.Value) {
			case ".nan", ".inf", "+.inf", "-.inf":
			default:
				if !yamlCoreNumber.MatchString(node.Value) {
					node.Tag = "!!str"
				}
			}
		}
	}
	for _, child := range node.Content {
		normalizeYAMLCore(child)
	}
}

func parseSkillDocument(content string) (map[string]any, string, error) {
	metadata := make(map[string]any)
	mapping, body, err := parseSkillMapping(content)
	if err == nil && mapping != nil {
		normalizeYAMLCore(mapping)
		err = mapping.Decode(&metadata)
	}
	return metadata, body, err
}

func parseSkillMapping(content string) (*yaml.Node, string, error) {
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	line, rest, _ := strings.Cut(content, "\n")
	if line != "---" {
		return nil, content, nil
	}
	header := rest
	for {
		line, next, more := strings.Cut(rest, "\n")
		if line == "---" {
			var document yaml.Node
			if err := yaml.Unmarshal([]byte(header[:len(header)-len(rest)]), &document); err != nil {
				return nil, "", err
			}
			if len(document.Content) == 0 {
				return nil, next, nil
			}
			mapping := document.Content[0]
			if mapping.Kind != yaml.MappingNode {
				return nil, "", errors.New("expected a YAML mapping")
			}
			return mapping, next, nil
		}
		if !more {
			return nil, "", errors.New("unclosed SKILL.md frontmatter")
		}
		rest = next
	}
}

func skillSlug(name string) string {
	var slug strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			slug.WriteRune(r)
		} else if slug.Len() > 0 && !strings.HasSuffix(slug.String(), "-") {
			slug.WriteByte('-')
		}
		if slug.Len() >= 24 {
			break
		}
	}
	if value := strings.TrimSuffix(slug.String(), "-"); value != "" {
		return value
	}
	return "skill"
}

func skillDocument(skill protocol.SkillBundle, name string) (string, error) {
	mapping, body, err := parseSkillMapping(skill.Content)
	if err != nil {
		return "", fmt.Errorf("invalid SKILL.md frontmatter: %w", err)
	}
	if mapping == nil {
		mapping = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	var nameNode *yaml.Node
	hasDescription := false
	for i := 0; i < len(mapping.Content); i += 2 {
		key := mapping.Content[i]
		if key.Kind == yaml.AliasNode {
			key = key.Alias
		}
		if key.Kind != yaml.ScalarNode {
			continue
		}
		switch key.Value {
		case "name":
			nameNode = mapping.Content[i+1]
		case "description":
			hasDescription = true
		}
	}
	if nameNode == nil {
		nameNode = &yaml.Node{}
		mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"}, nameNode)
	}
	nameNode.Kind, nameNode.Tag, nameNode.Style, nameNode.Value = yaml.ScalarNode, "!!str", 0, name
	nameNode.Alias, nameNode.Content = nil, nil
	if !hasDescription {
		description := strings.TrimSpace(skill.Description)
		if description == "" {
			description = strings.TrimSpace(skill.Name)
		}
		if description == "" {
			description = "Baton skill"
		}
		mapping.Content = append(mapping.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "description"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: description})
	}
	encoded, err := yaml.Marshal(mapping)
	return "---\n" + string(encoded) + "---\n" + body, err
}

func (m SkillManager) Cleanup(runID uuid.UUID) error {
	staging, err := m.openStaging(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer staging.Close()
	return staging.RemoveAll(runID.String())
}

func (m SkillManager) sweepStagedSkills() error {
	staging, err := m.openStaging(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer staging.Close()
	entries, err := fs.ReadDir(staging.FS(), ".")
	if err != nil {
		return err
	}
	var sweepErr error
	for _, entry := range entries {
		if id, err := uuid.Parse(entry.Name()); err == nil && id.String() == entry.Name() {
			sweepErr = errors.Join(sweepErr, staging.RemoveAll(entry.Name()))
		}
	}
	return sweepErr
}

// A legacy manifest cannot establish ownership at unlink time. Keep it as
// an exclusion record and leave the checkout untouched during recovery.
func (m SkillManager) legacySkillRoots(ctx context.Context, work *os.Root) (map[string]bool, error) {
	excluded := make(map[string]bool)
	dir := filepath.Join(m.DataDir, "manifests")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return excluded, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	info, err := work.Stat(".")
	if err != nil {
		return nil, err
	}
	workKey := directoryIdentity(resolvePath(filepath.Clean(work.Name())), info)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name, json := strings.CutSuffix(entry.Name(), ".json")
		id, err := uuid.Parse(name)
		if !json || err != nil || !entry.Type().IsRegular() {
			continue
		}
		var manifest skillManifest
		if err := readJSONFile(filepath.Join(dir, entry.Name()), &manifest); err != nil {
			return nil, err
		}
		if manifest.RunID != id || !filepath.IsAbs(manifest.WorkDir) {
			return nil, errors.New("invalid skill manifest")
		}
		key, err := directoryKey(manifest.WorkDir)
		if err != nil {
			return nil, err
		}
		if key != workKey {
			continue
		}
		for _, paths := range [][]string{manifest.OwnedRoots, manifest.Dirs, manifest.Files} {
			for _, rel := range paths {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if rest, ok := strings.CutPrefix(rel, skillBase+"/"); ok && fs.ValidPath(rest) {
					root, _, _ := strings.Cut(rest, "/")
					if strings.HasPrefix(root, "baton-") {
						excluded[root] = true
					}
				}
			}
		}
	}
	return excluded, ctx.Err()
}
