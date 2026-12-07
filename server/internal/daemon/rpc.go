package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

type rpcHandler struct {
	cfg     Config
	adapter agent.Adapter
	runtime protocol.RegisteredRuntime
	envs    *EnvironmentManager
	// models is shared with the runtime worker so run checks and the picker read one cache.
	models *modelCatalog
	// log records adapter failures locally; the wire error stays generic so it never carries local details.
	log func(error)
	// A new handler is constructed for each registered generation.
	mu         sync.Mutex
	candidates map[string]skillLocation
}

type skillLocation struct {
	root, rel string
}

func rpcFailure(code, message string) protocol.RPCResponsePayload {
	return protocol.RPCResponsePayload{Error: &protocol.RPCError{Code: code, Message: message}}
}

func rpcResult(value any) protocol.RPCResponsePayload {
	raw, err := encodeJSON(value)
	if err != nil {
		return rpcFailure("internal_error", "encode RPC result")
	}
	return protocol.RPCResponsePayload{OK: true, Result: raw}
}

func rpcParams(raw json.RawMessage, out any) bool {
	return len(raw) == 0 || json.Unmarshal(raw, out) == nil
}

func (h *rpcHandler) handle(ctx context.Context, req protocol.RPCRequestPayload) protocol.RPCResponsePayload {
	switch req.Method {
	case protocol.RPCReadyPullRequest:
		var in protocol.ReadyPullRequestRequest
		if !rpcParams(req.Params, &in) || markPullRequestReady(ctx, in) != nil {
			return rpcFailure("pr_ready_failed", "could not mark pull request ready")
		}
		return rpcResult(protocol.ReadyPullRequestResponse{Ready: true})
	case protocol.RPCBrowseDirs:
		var in protocol.BrowseDirsRequest
		if !rpcParams(req.Params, &in) {
			return rpcFailure("invalid_path", "invalid directory request")
		}
		return browseDirs(ctx, h.cfg.BrowseRoot, in.Path)
	case protocol.RPCScanSkills:
		return h.scanSkills(ctx)
	case protocol.RPCReadSkill:
		var in protocol.ReadSkillRequest
		if !rpcParams(req.Params, &in) {
			return rpcFailure("candidate_not_found", "unknown skill candidate")
		}
		h.mu.Lock()
		location, ok := h.candidates[in.CandidateID]
		h.mu.Unlock()
		if !ok {
			return rpcFailure("candidate_not_found", "unknown skill candidate")
		}
		skill, _, err := loadLocalSkill(ctx, location)
		if err != nil {
			return rpcFailure("invalid_skill", "skill is unavailable or exceeds import limits")
		}
		return rpcResult(protocol.ReadSkillResponse{Skill: skill})
	case protocol.RPCGenerateAgent:
		var in protocol.GenerateAgentRequest
		if !rpcParams(req.Params, &in) || strings.TrimSpace(in.Prompt) == "" {
			return rpcFailure("invalid_request", "a generation prompt is required")
		}
		models := in.AvailableModels
		if len(models) == 0 {
			models = h.localModelIDs(ctx)
		}
		out, err := h.adapter.GenerateDraft(ctx, agent.GenerateOptions{
			Prompt: in.Prompt, ExistingSkills: in.ExistingSkills, CurrentDraft: in.CurrentDraft, History: in.History,
			AvailableModels: models, LocalUserConfigDir: h.cfg.LocalUserConfigDir, Timeout: 55 * time.Second,
		})
		if err != nil {
			h.logError(fmt.Errorf("agent.generate: %w", err))
			return rpcFailure("generation_failed", "could not generate an agent draft")
		}
		return rpcResult(out)
	case protocol.RPCListModels:
		var in protocol.ListModelsRequest
		if !rpcParams(req.Params, &in) {
			return rpcFailure("invalid_request", "invalid model list request")
		}
		out, err := h.modelCatalog().Get(ctx, in.Refresh)
		if err != nil {
			h.logError(fmt.Errorf("models.list: %w", err))
			return rpcFailure("list_models_failed", "could not list available models")
		}
		return rpcResult(out)
	case protocol.RPCProviderStatus:
		out, err := h.adapter.ProviderStatus(ctx, agent.ProviderStatusOptions{
			LocalUserConfigDir: h.cfg.LocalUserConfigDir,
			Timeout:            20 * time.Second,
		})
		if err != nil {
			h.logError(fmt.Errorf("providers.status: %w", err))
			return rpcFailure("provider_status_failed", "could not inspect provider status")
		}
		if out.Providers == nil {
			out.Providers = []protocol.RuntimeProviderStatus{}
		}
		return rpcResult(out)
	case protocol.RPCEnvironmentListSpecs:
		var in protocol.EnvironmentListSpecsRequest
		if !rpcParams(req.Params, &in) {
			return rpcFailure("invalid_request", "invalid environment specs request")
		}
		mgr := h.environmentManager()
		specs, err := mgr.ListSpecs(h.cfg, in)
		if err != nil {
			return mapEnvironmentRPCError(err)
		}
		return rpcResult(protocol.EnvironmentListSpecsResponse{Specs: specs})
	case protocol.RPCEnvironmentControl:
		var in protocol.EnvironmentControlRequest
		if !rpcParams(req.Params, &in) {
			return rpcFailure("invalid_request", "invalid environment control request")
		}
		mgr := h.environmentManager()
		snap, err := mgr.Control(ctx, h.cfg, h.runtime.ID, h.runtime.Generation, in)
		if err != nil {
			return mapEnvironmentRPCError(err)
		}
		return rpcResult(protocol.EnvironmentControlResponse{Environment: snap})
	case protocol.RPCEnvironmentLogs:
		var in protocol.EnvironmentLogsRequest
		if !rpcParams(req.Params, &in) {
			return rpcFailure("invalid_request", "invalid environment logs request")
		}
		mgr := h.environmentManager()
		logs, err := mgr.Logs(in)
		if err != nil {
			return mapEnvironmentRPCError(err)
		}
		return rpcResult(logs)
	default:
		return rpcFailure("unknown_method", "unsupported daemon RPC")
	}
}

// localModelIDs lists this adapter's models for a draft request that arrived without any. A failure only
// means the draft keeps its current model.
func (h *rpcHandler) localModelIDs(ctx context.Context) []string {
	out, err := h.modelCatalog().Get(ctx, false)
	if err != nil {
		h.logError(fmt.Errorf("agent.generate: list models: %w", err))
		return nil
	}
	ids := make([]string, 0, len(out.Models))
	for _, model := range out.Models {
		if id := strings.TrimSpace(model.ID); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func (h *rpcHandler) modelCatalog() *modelCatalog {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.models == nil {
		h.models = newModelCatalog(h.adapter, h.cfg.LocalUserConfigDir)
	}
	return h.models
}

func (h *rpcHandler) environmentManager() *EnvironmentManager {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.envs == nil {
		h.envs = NewEnvironmentManager(nil, nil)
	}
	return h.envs
}

func mapEnvironmentRPCError(err error) protocol.RPCResponsePayload {
	switch {
	case errors.Is(err, errEnvForbidden):
		return rpcFailure("forbidden", "environment path is outside the allowed workdir")
	case errors.Is(err, errEnvNotFound):
		return rpcFailure("not_found", "environment not found")
	case errors.Is(err, errEnvInvalidPath):
		return rpcFailure("invalid_path", "environment directory is unavailable")
	default:
		return rpcFailure("invalid_spec", "environment configuration or command failed")
	}
}

func (h *rpcHandler) logError(err error) {
	if h.log != nil {
		h.log(err)
	}
}

func browseDirs(ctx context.Context, base, requested string) protocol.RPCResponsePayload {
	if requested == "" {
		requested = base
	}
	if strings.ContainsRune(requested, 0) {
		return rpcFailure("invalid_path", "invalid directory path")
	}
	for _, part := range strings.Split(filepath.ToSlash(requested), "/") {
		if part == ".." {
			return rpcFailure("forbidden", "path traversal is not allowed")
		}
	}
	if !filepath.IsAbs(requested) {
		requested = filepath.Join(base, requested)
	}
	canonical, err := filepath.EvalSymlinks(requested)
	if err != nil {
		return rpcFailure("invalid_path", "directory is unavailable")
	}
	rel, ok := within(base, canonical)
	if !ok {
		return rpcFailure("forbidden", "directory is outside the browse root")
	}
	dir, err := openBrowseDirectory(ctx, base, rel)
	if err != nil {
		return rpcFailure("invalid_path", "could not read the directory")
	}
	defer dir.Close()
	out := protocol.BrowseDirsResponse{
		CurrentPath: canonical, HomePath: base, Entries: []protocol.DirEntry{},
		IsGitRepo: isGitRepository(ctx, canonical),
	}
	if rel != "." {
		out.ParentPath = filepath.Dir(canonical)
	}
	const maxEntries = 500
	for {
		if ctx.Err() != nil {
			return rpcFailure("cancelled", "directory browse was cancelled")
		}
		entries, err := dir.ReadDir(256)
		for _, entry := range entries {
			if entry.IsDir() {
				out.Entries = append(out.Entries, protocol.DirEntry{Name: entry.Name()})
			}
		}
		slices.SortFunc(out.Entries, func(a, b protocol.DirEntry) int { return strings.Compare(a.Name, b.Name) })
		if len(out.Entries) > maxEntries {
			out.Truncated = true
			out.Entries = out.Entries[:maxEntries]
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return rpcFailure("invalid_path", "could not read the directory")
		}
	}
	for i := range out.Entries {
		out.Entries[i].Path = filepath.Join(canonical, out.Entries[i].Name)
	}
	return rpcResult(out)
}

func skillDirSource(dir string) string {
	return agent.SkillDirSource(dir)
}

func (h *rpcHandler) scanSkills(ctx context.Context) protocol.RPCResponsePayload {
	out := protocol.ScanSkillsResponse{Skills: []protocol.LocalSkillCandidate{}}
	var locations []skillLocation
	visited := make(map[skillLocation]bool)
	for _, dir := range h.cfg.SkillScanDirs {
		if ctx.Err() != nil {
			return rpcFailure("cancelled", "skill scan was cancelled")
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		root, err := openSkillScanRoot(abs)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(root.FS(), ".")
		root.Close()
		if err != nil {
			continue
		}
		source := skillDirSource(abs)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return rpcFailure("cancelled", "skill scan was cancelled")
			}
			if !entry.IsDir() {
				continue
			}
			location := skillLocation{root: abs, rel: entry.Name()}
			if visited[location] {
				continue
			}
			visited[location] = true
			skill, total, err := loadLocalSkill(ctx, location)
			if ctx.Err() != nil {
				return rpcFailure("cancelled", "skill scan was cancelled")
			}
			if err != nil {
				continue
			}
			locations = append(locations, location)
			out.Skills = append(out.Skills, protocol.LocalSkillCandidate{
				Name: skill.Name, Description: skill.Description,
				FileCount: 1 + len(skill.Files), TotalBytes: total,
				Source: source,
			})
		}
	}
	h.mu.Lock()
	known := make(map[skillLocation]string, len(h.candidates))
	for id, location := range h.candidates {
		known[location] = id
	}
	candidates := make(map[string]skillLocation, len(locations))
	for i, location := range locations {
		id := known[location]
		if id == "" {
			id = uuid.NewString()
		}
		candidates[id] = location
		out.Skills[i].CandidateID = id
	}
	h.candidates = candidates
	h.mu.Unlock()
	return rpcResult(out)
}

func openSkillScanRoot(abs string) (*os.Root, error) {
	base, rel := filepath.Dir(abs), filepath.Base(abs)
	if home, err := os.UserHomeDir(); err == nil {
		if fromHome, ok := within(home, abs); ok {
			base, rel = home, fromHome
		}
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return openDirectoryTree(parent, rel)
}

func loadLocalSkill(ctx context.Context, location skillLocation) (protocol.SkillBundle, int64, error) {
	var skill protocol.SkillBundle
	parent, err := openSkillScanRoot(location.root)
	if err != nil {
		return skill, 0, err
	}
	defer parent.Close()
	root, err := openDirectoryTree(parent, location.rel)
	if err != nil {
		return skill, 0, err
	}
	defer root.Close()
	const maxSkillFile, maxSupporting, maxLocalSkillFiles = 1 << 20, 8 << 20, 512
	var supporting int64
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		count++
		if count > maxLocalSkillFiles || strings.ContainsAny(rel, "\\\x00") {
			return errors.New("invalid skill path or too many skill files")
		}
		limit := int64(maxSkillFile)
		if rel != "SKILL.md" {
			limit = min(limit, maxSupporting-supporting)
		}
		content, err := readSkillFile(root, rel, limit)
		if err != nil || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
			return errors.New("skill contains an invalid text file")
		}
		if rel == "SKILL.md" {
			skill.Content = content
		} else {
			supporting += int64(len(content))
			skill.Files = append(skill.Files, protocol.SkillFileBundle{RelPath: rel, Content: content})
		}
		return nil
	})
	if err != nil {
		return skill, 0, err
	}
	metadata, _, err := parseSkillDocument(skill.Content)
	skill.Name, _ = metadata["name"].(string)
	skill.Description, _ = metadata["description"].(string)
	if err != nil || strings.TrimSpace(skill.Name) == "" || strings.TrimSpace(skill.Description) == "" {
		return skill, 0, errors.New("skill frontmatter must supply a name and description")
	}
	return skill, int64(len(skill.Content)) + supporting, nil
}
