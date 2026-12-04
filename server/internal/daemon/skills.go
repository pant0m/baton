package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

const (
	skillBase     = ".pi/skills"
	runSkillsDir  = "run-skills"
	skillCacheDir = "skill-cache"
	runPluginsDir = "run-plugins"
)

var errSkillResolveMismatch = errors.New("resolved skill bundle hash mismatch")

type skillCacheFileMeta struct {
	RelPath string `json:"rel_path"`
	Size    int64  `json:"size"`
}

type skillCacheEntry struct {
	ContentHash   string               `json:"content_hash"`
	HashDir       string               `json:"hash_dir"`
	Slug          string               `json:"slug"`
	CanonicalName string               `json:"canonical_name"`
	Description   string               `json:"description"`
	Files         []skillCacheFileMeta `json:"files,omitempty"`
}

var repoSkillRoots = []string{skillBase, ".agents/skills", ".claude/skills"}

type SkillManager struct{ DataDir string }

type skillManifest struct {
	RunID      uuid.UUID `json:"run_id"`
	WorkDir    string    `json:"work_dir"`
	Dirs       []string  `json:"dirs"`
	Files      []string  `json:"files"`
	OwnedRoots []string  `json:"owned_roots"`
}

func skillPathsOf(skills []agent.StagedSkill) []string {
	if len(skills) == 0 {
		return nil
	}
	out := make([]string, 0, len(skills))
	for _, s := range skills {
		if s.DirPath != "" {
			out = append(out, s.DirPath)
		}
	}
	return out
}

func (m SkillManager) inject(ctx context.Context, _ uuid.UUID, root *os.Root, skills []protocol.SkillBundle) ([]agent.StagedSkill, error) {
	excluded, err := m.legacySkillRoots(ctx, root)
	if err != nil {
		return nil, err
	}
	staged, _, err := repoSkills(ctx, root, excluded)
	if err != nil || len(skills) == 0 {
		return staged, err
	}
	staging, err := m.openStagingDir(runSkillsDir, true)
	if err != nil {
		return nil, err
	}
	defer staging.Close()
	cacheRoot, err := m.openStagingDir(skillCacheDir, true)
	if err != nil {
		return nil, err
	}
	defer cacheRoot.Close()

	for _, skill := range skills {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, err := stageSkillBundle(ctx, staging, cacheRoot, skill)
		if err != nil {
			return nil, err
		}
		staged = append(staged, entry)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return staged, nil
}

func (m SkillManager) injectRefs(
	ctx context.Context,
	root *os.Root,
	refs []protocol.SkillRef,
	fetch func(context.Context, []protocol.ResolveRunSkillRef) ([]protocol.SkillBundle, error),
) ([]agent.StagedSkill, error) {
	excluded, err := m.legacySkillRoots(ctx, root)
	if err != nil {
		return nil, err
	}
	staged, _, err := repoSkills(ctx, root, excluded)
	if err != nil || len(refs) == 0 {
		return staged, err
	}
	staging, err := m.openStagingDir(runSkillsDir, true)
	if err != nil {
		return nil, err
	}
	defer staging.Close()
	cacheRoot, err := m.openStagingDir(skillCacheDir, true)
	if err != nil {
		return nil, err
	}
	defer cacheRoot.Close()

	resolved := make([]agent.StagedSkill, len(refs))
	cached := make([]bool, len(refs))
	type refKey struct {
		id   uuid.UUID
		hash string
	}
	var missing []protocol.ResolveRunSkillRef
	missingSeen := make(map[refKey]bool)
	for i, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if hit, ok := lookupCachedSkill(staging, cacheRoot, ref); ok {
			resolved[i] = hit
			cached[i] = true
			continue
		}
		key := refKey{id: ref.ID, hash: ref.ContentHash}
		if !missingSeen[key] {
			missingSeen[key] = true
			missing = append(missing, protocol.ResolveRunSkillRef{
				ID:          ref.ID,
				Source:      ref.Source,
				ContentHash: ref.ContentHash,
			})
		}
	}

	if len(missing) > 0 {
		if fetch == nil {
			return nil, errors.New("skill bundle resolver is unavailable")
		}
		fetched, err := fetch(ctx, missing)
		if err != nil {
			return nil, err
		}
		byKey := make(map[refKey]protocol.SkillBundle, len(fetched))
		for _, bundle := range fetched {
			gotHash := protocol.SkillBundleHash(bundle)
			bundle.ContentHash = gotHash
			bundle.SizeBytes = protocol.SkillBundleSizeBytes(bundle)
			byKey[refKey{id: bundle.ID, hash: gotHash}] = bundle
		}
		for i, ref := range refs {
			if cached[i] {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			bundle, ok := byKey[refKey{id: ref.ID, hash: ref.ContentHash}]
			if !ok {
				return nil, fmt.Errorf("%w: skill %s (%s)", errSkillResolveMismatch, ref.Name, ref.ID)
			}
			if bundle.Source == "" {
				bundle.Source = ref.Source
			}
			entry, err := stageSkillBundle(ctx, staging, cacheRoot, bundle)
			if err != nil {
				return nil, err
			}
			resolved[i] = entry
		}
	}
	return append(staged, resolved...), nil
}

func stageSkillBundle(ctx context.Context, staging, cacheRoot *os.Root, skill protocol.SkillBundle) (agent.StagedSkill, error) {
	canonicalName, description, doc, err := renderCanonicalSkillDocument(skill)
	if err != nil {
		return agent.StagedSkill{}, err
	}
	slug := skillSlug(canonicalName)
	files, err := prepareSkillFiles(doc, skill.Files)
	if err != nil {
		return agent.StagedSkill{}, err
	}
	hash12 := contentHash12("skill", slug, files)
	dirPath, err := stageContentAddressedDir(ctx, staging, hash12, slug, "SKILL.md", files)
	if err != nil {
		return agent.StagedSkill{}, err
	}
	if cacheRoot != nil {
		contentHash := skill.ContentHash
		if !protocol.IsValidSkillContentHash(contentHash) {
			contentHash = protocol.SkillBundleHash(skill)
		}
		if protocol.IsValidSkillContentHash(contentHash) {
			fileMeta := make([]skillCacheFileMeta, 0, len(files))
			for rel, body := range files {
				fileMeta = append(fileMeta, skillCacheFileMeta{RelPath: rel, Size: int64(len(body))})
			}
			slices.SortFunc(fileMeta, func(a, b skillCacheFileMeta) int {
				return strings.Compare(a.RelPath, b.RelPath)
			})
			_ = writeSkillCacheEntry(cacheRoot, skillCacheEntry{
				ContentHash:   contentHash,
				HashDir:       hash12,
				Slug:          slug,
				CanonicalName: canonicalName,
				Description:   description,
				Files:         fileMeta,
			})
		}
	}
	return agent.StagedSkill{
		Name:        canonicalName,
		Description: description,
		DirPath:     dirPath,
		Source:      stagedSkillSource(skill.Source, skill.ID),
	}, nil
}

func validSinglePathSegment(seg string) bool {
	return seg != "" && seg != "." && seg != ".." && !strings.HasPrefix(seg, ".") && !strings.ContainsAny(seg, "/\\\x00")
}

func writeSkillCacheEntry(cacheRoot *os.Root, entry skillCacheEntry) error {
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmpName := ".tmp-" + uuid.NewString()
	f, err := cacheRoot.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(raw)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = cacheRoot.Remove(tmpName)
		return err
	}
	src := filepath.Join(cacheRoot.Name(), tmpName)
	dst := filepath.Join(cacheRoot.Name(), entry.ContentHash+".json")
	if err := os.Rename(src, dst); err != nil {
		_ = cacheRoot.Remove(tmpName)
		return err
	}
	return nil
}

func lookupCachedSkill(staging, cacheRoot *os.Root, ref protocol.SkillRef) (agent.StagedSkill, bool) {
	if staging == nil || cacheRoot == nil || !protocol.IsValidSkillContentHash(ref.ContentHash) {
		return agent.StagedSkill{}, false
	}
	raw, err := readSkillFile(cacheRoot, ref.ContentHash+".json", 1<<20)
	if err != nil {
		return agent.StagedSkill{}, false
	}
	var entry skillCacheEntry
	if err := json.Unmarshal([]byte(raw), &entry); err != nil {
		return agent.StagedSkill{}, false
	}
	if entry.ContentHash != ref.ContentHash ||
		!validSinglePathSegment(entry.HashDir) ||
		!validSinglePathSegment(entry.Slug) ||
		strings.TrimSpace(entry.CanonicalName) == "" ||
		len(entry.Files) == 0 {
		return agent.StagedSkill{}, false
	}
	if !contentAddressedReady(staging, entry.HashDir, entry.Slug, "SKILL.md") {
		return agent.StagedSkill{}, false
	}
	for _, f := range entry.Files {
		if !validBundleRelPath(f.RelPath) {
			return agent.StagedSkill{}, false
		}
		target := path.Join(entry.HashDir, entry.Slug, f.RelPath)
		if err := checkDirs(staging, path.Dir(target)); err != nil {
			return agent.StagedSkill{}, false
		}
		info, err := staging.Lstat(target)
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			return agent.StagedSkill{}, false
		}
	}
	return agent.StagedSkill{
		Name:        entry.CanonicalName,
		Description: entry.Description,
		DirPath:     filepath.Join(staging.Name(), entry.HashDir, entry.Slug),
		Source:      stagedSkillSource(ref.Source, ref.ID),
	}, true
}

func (m SkillManager) stagePlugins(ctx context.Context, plugins []protocol.PluginBundle) ([]agent.StagedPlugin, error) {
	if len(plugins) == 0 {
		return nil, nil
	}
	staging, err := m.openStagingDir(runPluginsDir, true)
	if err != nil {
		return nil, err
	}
	defer staging.Close()

	out := make([]agent.StagedPlugin, 0, len(plugins))
	for _, plugin := range plugins {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, err := preparePluginFiles(plugin)
		if err != nil {
			return nil, err
		}
		slug := pluginSlug(plugin.Name)
		hash12 := contentHash12("plugin:"+plugin.Name+"@"+plugin.Version, slug, files)
		dirPath, err := stageContentAddressedDir(ctx, staging, hash12, slug, ".claude-plugin/plugin.json", files)
		if err != nil {
			return nil, err
		}
		out = append(out, agent.StagedPlugin{
			ID:        plugin.ID.String(),
			Name:      plugin.Name,
			Version:   plugin.Version,
			DirPath:   dirPath,
			HooksJSON: plugin.HooksJSON,
			MCPJSON:   plugin.MCPJSON,
		})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func prepareSkillFiles(doc string, extra []protocol.SkillFileBundle) (map[string]string, error) {
	files := map[string]string{"SKILL.md": doc}
	for _, file := range extra {
		if !validBundleRelPath(file.RelPath) {
			return nil, errors.New("invalid skill file path")
		}
		if _, exists := files[file.RelPath]; exists {
			return nil, fmt.Errorf("duplicate skill file path %q", file.RelPath)
		}
		files[file.RelPath] = file.Content
	}
	return files, nil
}

func preparePluginFiles(plugin protocol.PluginBundle) (map[string]string, error) {
	files := make(map[string]string, len(plugin.Files)+3)
	for _, file := range plugin.Files {
		if !validBundleRelPath(file.RelPath) {
			return nil, errors.New("invalid plugin file path")
		}
		files[file.RelPath] = file.Content
	}
	if manifest, ok := nonEmptyJSONObject(plugin.ManifestJSON); ok {
		files[".claude-plugin/plugin.json"] = manifest
	} else if _, exists := files[".claude-plugin/plugin.json"]; !exists {
		fallback, err := json.Marshal(map[string]string{
			"name":    plugin.Name,
			"version": plugin.Version,
		})
		if err != nil {
			return nil, err
		}
		files[".claude-plugin/plugin.json"] = string(fallback)
	}
	if hooks, ok := nonEmptyJSONObject(plugin.HooksJSON); ok {
		files["hooks/hooks.json"] = hooks
	}
	if mcp, ok := nonEmptyJSONObject(plugin.MCPJSON); ok {
		files[".mcp.json"] = mcp
	}
	return files, nil
}

func validBundleRelPath(rel string) bool {
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsAny(rel, "\\\x00") {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func nonEmptyJSONObject(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || len(obj) == 0 {
		return "", false
	}
	return string(trimmed), true
}

func stagedFileMode(content string) os.FileMode {
	if strings.HasPrefix(content, "#!") {
		return 0700
	}
	return 0600
}

func contentHash12(namespace, slug string, files map[string]string) string {
	h := sha256.New()
	writeField := func(s string) {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	writeField(namespace)
	writeField(slug)
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		writeField(k)
		writeField(files[k])
		if stagedFileMode(files[k]) == 0700 {
			writeField("mode:0700")
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func contentAddressedReady(staging *os.Root, hashDir, slug, sentinelRel string) bool {
	if err := checkDirs(staging, path.Join(hashDir, slug)); err != nil {
		return false
	}
	info, err := staging.Lstat(path.Join(hashDir, slug, sentinelRel))
	return err == nil && info.Mode().IsRegular()
}

func contentAddressedFilesReady(staging *os.Root, hashDir, slug, sentinelRel string, files map[string]string) bool {
	if !contentAddressedReady(staging, hashDir, slug, sentinelRel) {
		return false
	}
	for rel, content := range files {
		target := path.Join(hashDir, slug, rel)
		if err := checkDirs(staging, path.Dir(target)); err != nil {
			return false
		}
		info, err := staging.Lstat(target)
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(content)) {
			return false
		}
	}
	return true
}

// stageContentAddressedDir atomically materializes files under
// <staging>/<hashDir>/<slug>/ via a unique temporary directory and rename so
// concurrent runs never race and repeated runs reuse the exact same path.
func stageContentAddressedDir(ctx context.Context, staging *os.Root, hashDir, slug, sentinelRel string, files map[string]string) (string, error) {
	finalDir := filepath.Join(staging.Name(), hashDir, slug)
	if contentAddressedFilesReady(staging, hashDir, slug, sentinelRel, files) {
		return finalDir, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	tmpName := ".tmp-" + uuid.NewString()
	if err := staging.Mkdir(tmpName, 0700); err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = staging.RemoveAll(tmpName)
		}
	}()

	tmpRoot, err := openDirectoryTree(staging, tmpName)
	if err != nil {
		return "", err
	}
	if err := tmpRoot.Mkdir(slug, 0700); err != nil {
		tmpRoot.Close()
		return "", err
	}

	// Write files in deterministic order (with sentinel first when present).
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if idx := slices.Index(keys, sentinelRel); idx > 0 {
		keys = append([]string{sentinelRel}, slices.Delete(keys, idx, idx+1)...)
	}

	for _, rel := range keys {
		if err := ctx.Err(); err != nil {
			tmpRoot.Close()
			return "", err
		}
		target := path.Join(slug, rel)
		if err := tmpRoot.MkdirAll(path.Dir(target), 0700); err != nil {
			tmpRoot.Close()
			return "", err
		}
		f, err := tmpRoot.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, stagedFileMode(files[rel]))
		if err != nil {
			tmpRoot.Close()
			return "", err
		}
		_, writeErr := io.WriteString(f, files[rel])
		if err := errors.Join(writeErr, f.Close()); err != nil {
			tmpRoot.Close()
			return "", err
		}
	}
	if err := tmpRoot.Close(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	srcPath := filepath.Join(staging.Name(), tmpName)
	dstPath := filepath.Join(staging.Name(), hashDir)
	if err := os.Rename(srcPath, dstPath); err != nil {
		// Another concurrent run may have finished staging the exact same hashDir.
		if contentAddressedFilesReady(staging, hashDir, slug, sentinelRel, files) {
			return finalDir, nil
		}
		// Replace an incomplete or damaged directory left on disk.
		broken := ".tmp-broken-" + uuid.NewString()
		if moveErr := os.Rename(dstPath, filepath.Join(staging.Name(), broken)); moveErr == nil {
			_ = staging.RemoveAll(broken)
			if retryErr := os.Rename(srcPath, dstPath); retryErr == nil {
				committed = true
				return finalDir, nil
			}
			if contentAddressedFilesReady(staging, hashDir, slug, sentinelRel, files) {
				return finalDir, nil
			}
		}
		return "", err
	}
	committed = true
	return finalDir, nil
}

// extractPluginFallbackAssets extracts skills/*/SKILL.md and .mcp.json servers
// from staged plugins for engines without native --plugin-dir support.
func extractPluginFallbackAssets(ctx context.Context, plugins []agent.StagedPlugin) ([]agent.StagedSkill, []protocol.MCPServerConfig, error) {
	var skills []agent.StagedSkill
	var mcpServers []protocol.MCPServerConfig
	seenSkillDirs := make(map[string]bool)

	for _, plugin := range plugins {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(plugin.DirPath) == "" {
			continue
		}
		pluginRoot, err := os.OpenRoot(plugin.DirPath)
		if err != nil {
			continue
		}
		if err := checkDirs(pluginRoot, "skills"); err == nil {
			if skillsRoot, openErr := openDirectoryTree(pluginRoot, "skills"); openErr == nil {
				if entries, readErr := fs.ReadDir(skillsRoot.FS(), "."); readErr == nil {
					for _, entry := range entries {
						if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
							continue
						}
						docRel := path.Join(entry.Name(), "SKILL.md")
						data, readSkillErr := readSkillFile(skillsRoot, docRel, 1<<20)
						if readSkillErr != nil {
							continue
						}
						meta, _, parseErr := parseSkillDocument(data)
						if parseErr != nil {
							continue
						}
						name, _ := meta["name"].(string)
						if strings.TrimSpace(name) == "" {
							name = entry.Name()
						}
						desc, _ := meta["description"].(string)
						if strings.TrimSpace(desc) == "" {
							desc = plugin.Name
						}
						dirPath := filepath.Join(plugin.DirPath, "skills", entry.Name())
						if !seenSkillDirs[dirPath] {
							seenSkillDirs[dirPath] = true
							skills = append(skills, agent.StagedSkill{
								Name:        strings.TrimSpace(name),
								Description: strings.TrimSpace(desc),
								DirPath:     dirPath,
								Source:      "plugin:" + plugin.Name,
							})
						}
					}
				}
				skillsRoot.Close()
			}
		}

		mcpRaw := plugin.MCPJSON
		if _, ok := nonEmptyJSONObject(mcpRaw); !ok {
			if rawText, readErr := readSkillFile(pluginRoot, ".mcp.json", 512<<10); readErr == nil {
				mcpRaw = json.RawMessage(rawText)
			}
		}
		pluginRoot.Close()

		if parsed := parsePluginMCPServers(mcpRaw, plugin.DirPath); len(parsed) > 0 {
			mcpServers = append(mcpServers, parsed...)
		}
	}
	return skills, mcpServers, nil
}

type rawPluginMCPServer struct {
	Type        string            `json:"type"`
	Transport   string            `json:"transport"`
	Description string            `json:"description"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env"`
	Cwd         string            `json:"cwd"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers"`
}

func parsePluginMCPServers(raw json.RawMessage, pluginDir string) []protocol.MCPServerConfig {
	text, ok := nonEmptyJSONObject(raw)
	if !ok {
		return nil
	}
	var envelope struct {
		MCPServers map[string]rawPluginMCPServer `json:"mcpServers"`
	}
	var serverMap map[string]rawPluginMCPServer
	if err := json.Unmarshal([]byte(text), &envelope); err == nil && len(envelope.MCPServers) > 0 {
		serverMap = envelope.MCPServers
	} else {
		var flat map[string]rawPluginMCPServer
		if err := json.Unmarshal([]byte(text), &flat); err == nil && len(flat) > 0 {
			serverMap = flat
		}
	}
	if len(serverMap) == 0 {
		return nil
	}

	expand := func(s string) string {
		if pluginDir == "" || !strings.Contains(s, "${CLAUDE_PLUGIN_ROOT}") {
			return s
		}
		return strings.ReplaceAll(s, "${CLAUDE_PLUGIN_ROOT}", pluginDir)
	}

	names := make([]string, 0, len(serverMap))
	for name := range serverMap {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]protocol.MCPServerConfig, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		srv := serverMap[name]
		transport := strings.ToLower(strings.TrimSpace(srv.Type))
		if transport == "" {
			transport = strings.ToLower(strings.TrimSpace(srv.Transport))
		}
		if transport == "" {
			if strings.TrimSpace(srv.Command) != "" {
				transport = "stdio"
			} else if strings.TrimSpace(srv.URL) != "" {
				transport = "http"
			}
		}
		cfg := protocol.MCPServerConfig{
			Name:        strings.TrimSpace(name),
			Transport:   transport,
			Description: strings.TrimSpace(srv.Description),
		}
		switch transport {
		case "stdio":
			cfg.Command = expand(strings.TrimSpace(srv.Command))
			if cfg.Command == "" {
				continue
			}
			if len(srv.Args) > 0 {
				cfg.Args = make([]string, len(srv.Args))
				for i, a := range srv.Args {
					cfg.Args[i] = expand(a)
				}
			}
			if len(srv.Env) > 0 {
				cfg.Env = make(map[string]string, len(srv.Env))
				for k, v := range srv.Env {
					cfg.Env[k] = expand(v)
				}
			}
			cfg.Cwd = expand(strings.TrimSpace(srv.Cwd))
		case "http", "sse":
			cfg.URL = expand(strings.TrimSpace(srv.URL))
			if cfg.URL == "" {
				continue
			}
			if len(srv.Headers) > 0 {
				cfg.Headers = make(map[string]string, len(srv.Headers))
				for k, v := range srv.Headers {
					cfg.Headers[k] = expand(v)
				}
			}
		default:
			continue
		}
		out = append(out, cfg)
	}
	return out
}

func (m SkillManager) openStaging(create bool) (*os.Root, error) {
	return m.openStagingDir(runSkillsDir, create)
}

func (m SkillManager) openStagingDir(subdir string, create bool) (*os.Root, error) {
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
		if err := data.Mkdir(subdir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	return openDirectoryTree(data, subdir)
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

func repoSkills(ctx context.Context, root *os.Root, excluded map[string]bool) ([]agent.StagedSkill, map[string]bool, error) {
	names := make(map[string]bool)
	seen := make(map[string]bool)
	var skills []agent.StagedSkill
	for _, base := range repoSkillRoots {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		var rootExcluded map[string]bool
		if base == skillBase {
			rootExcluded = excluded
		}
		if err := scanRepoSkillRoot(ctx, root, base, rootExcluded, names, seen, &skills); err != nil {
			return nil, nil, err
		}
	}
	return skills, names, nil
}

func scanRepoSkillRoot(ctx context.Context, root *os.Root, base string, excluded, names, seen map[string]bool, out *[]agent.StagedSkill) error {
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
		*out = append(*out, agent.StagedSkill{
			Name:        strings.TrimSpace(name),
			Description: strings.TrimSpace(description),
			DirPath:     filepath.Join(skills.Name(), filepath.FromSlash(skillPath)),
			Source:      "repo",
		})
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
	return slugify(name, 24, "skill")
}

func pluginSlug(name string) string {
	return slugify(name, 48, "plugin")
}

func slugify(name string, maxLen int, fallback string) string {
	var slug strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			slug.WriteRune(r)
		} else if slug.Len() > 0 && !strings.HasSuffix(slug.String(), "-") {
			slug.WriteByte('-')
		}
		if slug.Len() >= maxLen {
			break
		}
	}
	if value := strings.TrimSuffix(slug.String(), "-"); value != "" {
		return value
	}
	return fallback
}

// renderCanonicalSkillDocument preserves the skill's original frontmatter name
// and description (avoiding random per-run prefix rewrites) while ensuring valid
// YAML frontmatter with both name and description present.
func renderCanonicalSkillDocument(skill protocol.SkillBundle) (canonicalName, description, doc string, err error) {
	mapping, body, err := parseSkillMapping(skill.Content)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid SKILL.md frontmatter: %w", err)
	}
	var nameNode, descNode *yaml.Node
	if mapping != nil {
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
				descNode = mapping.Content[i+1]
			}
		}
	}

	if nameNode != nil && nameNode.Kind == yaml.ScalarNode && strings.TrimSpace(nameNode.Value) != "" {
		canonicalName = strings.TrimSpace(nameNode.Value)
	} else {
		canonicalName = strings.TrimSpace(skill.Name)
		if canonicalName == "" {
			canonicalName = "skill"
		}
	}

	if descNode != nil && descNode.Kind == yaml.ScalarNode && strings.TrimSpace(descNode.Value) != "" {
		description = strings.TrimSpace(descNode.Value)
	} else {
		description = strings.TrimSpace(skill.Description)
		if description == "" {
			description = canonicalName
		}
		if description == "" {
			description = "Baton skill"
		}
	}

	hasValidName := nameNode != nil && nameNode.Kind == yaml.ScalarNode && strings.TrimSpace(nameNode.Value) != ""
	hasValidDesc := descNode != nil && descNode.Kind == yaml.ScalarNode && strings.TrimSpace(descNode.Value) != ""
	if mapping != nil && hasValidName && hasValidDesc {
		return canonicalName, description, skill.Content, nil
	}

	if mapping == nil {
		mapping = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	if !hasValidName {
		if nameNode == nil {
			nameNode = &yaml.Node{}
			mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"}, nameNode)
		}
		nameNode.Kind, nameNode.Tag, nameNode.Style, nameNode.Value = yaml.ScalarNode, "!!str", 0, canonicalName
		nameNode.Alias, nameNode.Content = nil, nil
	}
	if !hasValidDesc {
		if descNode == nil {
			descNode = &yaml.Node{}
			mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "description"}, descNode)
		}
		descNode.Kind, descNode.Tag, descNode.Style, descNode.Value = yaml.ScalarNode, "!!str", 0, description
		descNode.Alias, descNode.Content = nil, nil
	}
	encoded, err := yaml.Marshal(mapping)
	if err != nil {
		return "", "", "", err
	}
	return canonicalName, description, "---\n" + string(encoded) + "---\n" + body, nil
}

// skillDocument renders SKILL.md preserving the original canonical name when
// present, or falling back to defaultName when frontmatter omits it.
func skillDocument(skill protocol.SkillBundle, defaultName string) (string, error) {
	if strings.TrimSpace(skill.Name) == "" && strings.TrimSpace(defaultName) != "" {
		skill.Name = defaultName
	}
	_, _, doc, err := renderCanonicalSkillDocument(skill)
	return doc, err
}

// Cleanup removes any legacy per-run UUID staging directory. Content-addressed
// skill and plugin directories are shared safely across concurrent and repeated
// runs to maximize LLM prompt prefix-cache hits.
func (m SkillManager) Cleanup(runID uuid.UUID) error {
	staging, err := m.openStagingDir(runSkillsDir, false)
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
	var sweepErr error
	for _, subdir := range []string{runSkillsDir, skillCacheDir, runPluginsDir} {
		staging, err := m.openStagingDir(subdir, false)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			sweepErr = errors.Join(sweepErr, err)
			continue
		}
		entries, err := fs.ReadDir(staging.FS(), ".")
		if err != nil {
			staging.Close()
			sweepErr = errors.Join(sweepErr, err)
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".tmp-") {
				sweepErr = errors.Join(sweepErr, staging.RemoveAll(name))
				continue
			}
			if subdir == runSkillsDir {
				if id, err := uuid.Parse(name); err == nil && id.String() == name {
					sweepErr = errors.Join(sweepErr, staging.RemoveAll(name))
				}
			}
		}
		staging.Close()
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
