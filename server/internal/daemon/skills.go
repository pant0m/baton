package daemon

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

const skillBase = ".pi/skills"

type SkillManager struct{ DataDir string }

type skillManifest struct {
	RunID   uuid.UUID                 `json:"run_id"`
	WorkDir string                    `json:"work_dir"`
	Dirs    []string                  `json:"dirs"`
	Files   []string                  `json:"files"`
	Proofs  map[string]skillFileProof `json:"file_proofs,omitempty"`
	// Private roots enter this list after exclusive mkdir and before any file writes.
	OwnedRoots []string `json:"owned_roots"`
}

type skillFileProof struct {
	SHA256  [32]byte `json:"sha256"`
	Size    int64    `json:"size"`
	Device  uint64   `json:"device"`
	Inode   uint64   `json:"inode"`
	Created bool     `json:"created"`
}

func (p skillFileProof) matches(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return p.Created && info.Mode().IsRegular() && info.Size() == p.Size &&
		ok && uint64(stat.Dev) == p.Device && uint64(stat.Ino) == p.Inode
}

func (m SkillManager) manifestPath(id uuid.UUID) string {
	return filepath.Join(m.DataDir, "manifests", id.String()+".json")
}

func (m SkillManager) Inject(runID uuid.UUID, workDir string, skills []protocol.SkillBundle) ([]string, error) {
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return m.inject(runID, root, skills)
}

func (m SkillManager) inject(runID uuid.UUID, root *os.Root, skills []protocol.SkillBundle) ([]string, error) {
	paths, names, err := repoSkills(root)
	if err != nil || len(skills) == 0 {
		return paths, err
	}
	manifestPath := m.manifestPath(runID)
	if _, err := os.Lstat(manifestPath); err == nil {
		return nil, errors.New("a skill manifest already exists for this run")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	manifest := skillManifest{RunID: runID, WorkDir: root.Name(), Proofs: make(map[string]skillFileProof)}
	content := make(map[string]string)
	var privateRoots []string
	dirs := make(map[string]bool)
	for i, skill := range skills {
		label := skillSlug(skill.Name)
		name := fmt.Sprintf("baton-%s-%d-%s", uuid.NewString()[:8], i, label)
		for names[name] {
			name += "-x"
		}
		names[name] = true
		dir := path.Join(skillBase, name)
		privateRoots = append(privateRoots, dir)
		dirs[dir] = true
		doc, err := skillDocument(skill, name)
		if err != nil {
			return nil, err
		}
		files := append([]protocol.SkillFileBundle{{RelPath: "SKILL.md", Content: doc}}, skill.Files...)
		for _, file := range files {
			if !fs.ValidPath(file.RelPath) || file.RelPath == "." || strings.ContainsAny(file.RelPath, "\\\x00") {
				return nil, errors.New("invalid skill file path")
			}
			target := path.Join(dir, file.RelPath)
			if _, ok := content[target]; ok {
				return nil, errors.New("duplicate skill file path")
			}
			content[target] = file.Content
			manifest.Files = append(manifest.Files, target)
			manifest.Proofs[target] = skillFileProof{SHA256: sha256.Sum256([]byte(file.Content)), Size: int64(len(file.Content))}
			for parent := path.Dir(target); parent != dir; parent = path.Dir(parent) {
				dirs[parent] = true
			}
		}
	}
	for dir := range dirs {
		if _, ok := content[dir]; ok {
			return nil, errors.New("skill path is both a file and a directory")
		}
		manifest.Dirs = append(manifest.Dirs, dir)
	}
	slices.Sort(manifest.Dirs)
	save := func() error { return writeJSONAtomic(manifestPath, manifest) }
	if err := save(); err != nil {
		return nil, err
	}
	ensureDir := func(parent *os.Root, name, rel string) (*os.Root, error) {
		if err := parent.Mkdir(name, 0700); err == nil {
			manifest.Dirs = append(manifest.Dirs, rel)
			if err := save(); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		return openDirectoryTree(parent, name)
	}
	piRoot, err := ensureDir(root, ".pi", ".pi")
	if err != nil {
		return nil, err
	}
	defer piRoot.Close()
	skillRoot, err := ensureDir(piRoot, "skills", skillBase)
	if err != nil {
		return nil, err
	}
	defer skillRoot.Close()
	relative := func(p string) string { return strings.TrimPrefix(p, skillBase+"/") }
	for _, dir := range privateRoots {
		if err := skillRoot.Mkdir(relative(dir), 0700); err != nil {
			return nil, err
		}
		manifest.OwnedRoots = append(manifest.OwnedRoots, dir)
		if err := save(); err != nil {
			return nil, errors.Join(err, skillRoot.Remove(relative(dir)))
		}
		paths = append(paths, filepath.Join(root.Name(), filepath.FromSlash(dir)))
	}
	for _, dir := range manifest.Dirs {
		if dir != ".pi" && dir != skillBase && !slices.Contains(privateRoots, dir) {
			if err := skillRoot.Mkdir(relative(dir), 0700); err != nil {
				return nil, err
			}
		}
	}
	for _, rel := range manifest.Files {
		target := relative(rel)
		if err := checkDirs(skillRoot, path.Dir(target)); err != nil {
			return nil, err
		}
		f, err := skillRoot.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil {
			return nil, errors.Join(err, f.Close())
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil, errors.Join(errors.New("cannot record injected skill file identity"), f.Close())
		}
		proof := manifest.Proofs[rel]
		proof.Device, proof.Inode, proof.Created = uint64(stat.Dev), uint64(stat.Ino), true
		manifest.Proofs[rel] = proof
		if err := save(); err != nil {
			return nil, errors.Join(err, f.Close())
		}
		_, err = io.WriteString(f, content[rel])
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
	}
	return paths, nil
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
		f, err := root.OpenFile(component, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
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

func repoSkills(root *os.Root) ([]string, map[string]bool, error) {
	names := make(map[string]bool)
	var paths []string
	if err := checkDirs(root, skillBase); errors.Is(err, fs.ErrNotExist) {
		return paths, names, nil
	} else if err != nil {
		return nil, nil, err
	}
	skills, err := openDirectoryTree(root, skillBase)
	if err != nil {
		return nil, nil, err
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
		names[name] = true
		paths = append(paths, filepath.Join(skills.Name(), filepath.FromSlash(skillPath)))
	}
	var scan func(string) error
	scan = func(dir string) error {
		entries, err := fs.ReadDir(skills.FS(), dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name() == "SKILL.md" && entry.Type().IsRegular() {
				add(path.Join(dir, entry.Name()), dir)
				return nil
			}
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" {
				continue
			}
			rel := path.Join(dir, name)
			if entry.IsDir() {
				if err := scan(rel); err != nil {
					return err
				}
			} else if dir == "." && entry.Type().IsRegular() && strings.HasSuffix(name, ".md") {
				add(rel, rel)
			}
		}
		return nil
	}
	err = scan(".")
	return paths, names, err
}

func readSkillFile(root *os.Root, rel string, limit int64) (string, error) {
	if err := checkDirs(root, path.Dir(rel)); err != nil {
		return "", err
	}
	file, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	line, rest, _ := strings.Cut(content, "\n")
	if line != "---" {
		return metadata, content, nil
	}
	header := rest
	for {
		line, next, more := strings.Cut(rest, "\n")
		if line == "---" {
			var document yaml.Node
			err := yaml.Unmarshal([]byte(header[:len(header)-len(rest)]), &document)
			if err == nil && len(document.Content) != 0 {
				normalizeYAMLCore(&document)
				err = document.Decode(&metadata)
			}
			if metadata == nil {
				metadata = make(map[string]any)
			}
			return metadata, next, err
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
	metadata, body, err := parseSkillDocument(skill.Content)
	if err != nil {
		return "", fmt.Errorf("invalid SKILL.md frontmatter: %w", err)
	}
	metadata["name"] = name
	if desc, ok := metadata["description"].(string); !ok || strings.TrimSpace(desc) == "" {
		description := strings.TrimSpace(skill.Description)
		if description == "" {
			description = strings.TrimSpace(skill.Name)
		}
		if description == "" {
			description = "Baton skill"
		}
		metadata["description"] = description
	}
	encoded, err := yaml.Marshal(metadata)
	return "---\n" + string(encoded) + "---\n" + body, err
}

func (m SkillManager) Cleanup(runID uuid.UUID) error {
	return m.cleanup(runID, nil)
}

func (m SkillManager) cleanup(runID uuid.UUID, root *os.Root) error {
	filename := m.manifestPath(runID)
	var manifest skillManifest
	if err := readJSONFile(filename, &manifest); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if manifest.RunID != runID || !filepath.IsAbs(manifest.WorkDir) {
		return errors.New("invalid skill manifest")
	}
	if root != nil && filepath.Clean(root.Name()) != filepath.Clean(manifest.WorkDir) {
		return errors.New("skill manifest belongs to a different workspace directory")
	}
	if root == nil {
		var err error
		root, err = os.OpenRoot(manifest.WorkDir)
		if errors.Is(err, fs.ErrNotExist) {
			return os.Remove(filename)
		}
		if err != nil {
			return err
		}
		defer root.Close()
	}
	preserve := make(map[string]bool)
	remove := func(rel string, dir bool) error {
		owned := slices.ContainsFunc(manifest.OwnedRoots, func(base string) bool {
			return path.Dir(base) == skillBase && strings.HasPrefix(path.Base(base), "baton-") &&
				(rel == base || strings.HasPrefix(rel, base+"/"))
		})
		if !fs.ValidPath(rel) || rel == "." || preserve[rel] || (!owned && !(dir && (rel == ".pi" || rel == skillBase))) {
			return nil
		}
		keep := func() {
			for parent := path.Dir(rel); parent != "."; parent = path.Dir(parent) {
				preserve[parent] = true
			}
		}
		parent, err := openDirectoryTree(root, path.Dir(rel))
		if err != nil {
			keep()
			return nil
		}
		defer parent.Close()
		name := path.Base(rel)
		if !dir {
			if !ownedSkillFile(parent, name, manifest.Proofs[rel]) {
				keep()
				return nil
			}
		} else {
			info, err := parent.Lstat(name)
			if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
				return nil
			}
			if err != nil {
				return err
			}
		}
		err = parent.Remove(name)
		if errors.Is(err, fs.ErrNotExist) || (dir && (errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST))) {
			return nil
		}
		return err
	}
	var cleanupErr error
	for _, rel := range manifest.Files {
		cleanupErr = errors.Join(cleanupErr, remove(rel, false))
	}
	slices.SortFunc(manifest.Dirs, func(a, b string) int { return len(b) - len(a) })
	for _, rel := range manifest.Dirs {
		cleanupErr = errors.Join(cleanupErr, remove(rel, true))
	}
	if cleanupErr != nil {
		return cleanupErr
	}
	return os.Remove(filename)
}

func ownedSkillFile(root *os.Root, rel string, proof skillFileProof) bool {
	if !proof.Created {
		return false
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !proof.matches(info) {
		return false
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(f, proof.Size+1))
	if err != nil || size != proof.Size || [32]byte(hash.Sum(nil)) != proof.SHA256 {
		return false
	}
	current, err := root.Lstat(rel)
	return err == nil && proof.matches(current) && os.SameFile(info, current) && info.ModTime().Equal(current.ModTime())
}

func (m SkillManager) SweepLeftoverManifests() error {
	entries, err := os.ReadDir(filepath.Join(m.DataDir, "manifests"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var sweepErr error
	for _, entry := range entries {
		if id, err := uuid.Parse(strings.TrimSuffix(entry.Name(), ".json")); err == nil && strings.HasSuffix(entry.Name(), ".json") {
			sweepErr = errors.Join(sweepErr, m.Cleanup(id))
		}
	}
	return sweepErr
}
