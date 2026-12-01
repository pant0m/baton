package antigravity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	// antigravityRuleChunkBytes keeps every staged rules file safely below the
	// 24,000-byte per-file truncation limit enforced by Antigravity's `agy` CLI.
	antigravityRuleChunkBytes = 22_000

	antigravityAgentsDir   = ".agents"
	antigravityRulesDir    = ".agents/rules"
	antigravityHooksFile   = "hooks.json"
	antigravityHooksRel    = ".agents/hooks.json"
	antigravityHookKey     = "baton-steering"
	antigravityRulePrefix  = "baton-runtime-"
	antigravityRuleExplain = ".agents/rules/baton-runtime-*.md"
)

// SplitRuntimeRules splits agent rules into UTF-8 chunks of at most
// maxChunkBytes bytes each. It cuts at Markdown heading boundaries first, then
// paragraph and line boundaries, and only splits a single oversized line at a
// rune boundary. Concatenating the result reproduces the input. maxChunkBytes
// at or below zero selects antigravityRuleChunkBytes.
func SplitRuntimeRules(content string, maxChunkBytes int) []string {
	if maxChunkBytes <= 0 {
		maxChunkBytes = antigravityRuleChunkBytes
	}
	content = strings.ToValidUTF8(content, "")
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var chunks []string
	for len(content) > maxChunkBytes {
		cut := ruleChunkCut(content, maxChunkBytes)
		chunks = append(chunks, content[:cut])
		content = content[cut:]
	}
	return append(chunks, content)
}

// ruleCutClass is one preference tier of split boundaries; skip is how many
// separator bytes stay at the end of the chunk being closed.
type ruleCutClass struct {
	seps []string
	skip int
}

// ruleCutClasses lists boundary preferences from strongest to weakest.
var ruleCutClasses = []ruleCutClass{
	{seps: []string{"\n## ", "\n### ", "\n# "}, skip: 1},
	{seps: []string{"\n\n"}, skip: 2},
	{seps: []string{"\n"}, skip: 1},
}

// ruleChunkCut returns the byte index that closes the longest acceptable first
// chunk of content. content must be valid UTF-8 and longer than limit.
func ruleChunkCut(content string, limit int) int {
	window := content[:limit]
	for _, class := range ruleCutClasses {
		cut := 0
		for _, sep := range class.seps {
			if i := strings.LastIndex(window, sep); i > 0 && i+class.skip > cut {
				cut = i + class.skip
			}
		}
		if cut > 0 {
			return cut
		}
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(content[cut]) {
		cut--
	}
	if cut == 0 {
		// A single rune wider than the limit cannot be divided.
		_, size := utf8.DecodeRuneInString(content)
		return size
	}
	return cut
}

// StageAntigravityRules writes systemPrompt into workDir as size-bounded rule
// files under .agents/rules and hides them from Git through a temporary
// excludes file exported via GIT_CONFIG_* variables, so the working tree stays
// clean while the rules are visible to the CLI.
//
// The returned cleanup removes the staged files, any directory it created, and
// the temporary excludes file; it is safe to call more than once and is a no-op
// when there is nothing to stage. extraEnv carries only the Git configuration
// variables to merge into the agent environment.
func StageAntigravityRules(workDir, systemPrompt string, baseEnv map[string]string) (func(), map[string]string, error) {
	_, cleanup, extraEnv, err := StageAntigravityWorkspace(workDir, systemPrompt, nil, baseEnv)
	return cleanup, extraEnv, err
}

// StageAntigravityWorkspace stages size-bounded rule chunks under .agents/rules
// and/or a managed .agents/hooks.json file, hiding all staged artifacts from
// Git via a single temporary core.excludesFile. If an unmanaged .agents/hooks.json
// already exists in workDir, hooksStaged is returned as false without error.
func StageAntigravityWorkspace(workDir, systemPrompt string, hooksJSON []byte, baseEnv map[string]string) (bool, func(), map[string]string, error) {
	noop := func() {}
	if strings.TrimSpace(workDir) == "" {
		return false, noop, nil, nil
	}
	var chunks []string
	if strings.TrimSpace(systemPrompt) != "" {
		chunks = SplitRuntimeRules(systemPrompt, antigravityRuleChunkBytes)
	}

	root := filepath.Clean(workDir)
	agentsDir := filepath.Join(root, filepath.FromSlash(antigravityAgentsDir))
	rulesDir := filepath.Join(root, filepath.FromSlash(antigravityRulesDir))
	hooksPath := filepath.Join(agentsDir, antigravityHooksFile)

	canStageHooks := len(hooksJSON) > 0
	if canStageHooks {
		if info, statErr := os.Stat(agentsDir); statErr == nil && !info.IsDir() {
			canStageHooks = false
		} else if existing, readErr := os.ReadFile(hooksPath); readErr == nil {
			if !strings.Contains(string(existing), antigravityHookKey) {
				canStageHooks = false
			}
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return false, noop, nil, fmt.Errorf("inspect antigravity hooks: %w", readErr)
		}
	}

	if len(chunks) == 0 && !canStageHooks {
		return false, noop, nil, nil
	}

	createdAgents := !isDirectory(agentsDir)
	createdRules := len(chunks) > 0 && !isDirectory(rulesDir)
	if len(chunks) > 0 {
		if err := os.MkdirAll(rulesDir, 0o700); err != nil {
			return false, noop, nil, fmt.Errorf("create antigravity rules directory: %w", err)
		}
	} else if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		return false, noop, nil, fmt.Errorf("create antigravity directory: %w", err)
	}

	var staged []string
	discard := func() {
		for _, path := range staged {
			_ = os.Remove(path)
		}
		if createdRules {
			removeDirIfEmpty(rulesDir)
		}
		if createdAgents {
			removeDirIfEmpty(agentsDir)
		}
	}
	for i, chunk := range chunks {
		path := filepath.Join(rulesDir, fmt.Sprintf("%s%02d.md", antigravityRulePrefix, i+1))
		if err := writeRuleChunk(path, chunk); err != nil {
			discard()
			return false, noop, nil, err
		}
		staged = append(staged, path)
	}
	if canStageHooks {
		if err := writeRuleChunk(hooksPath, string(hooksJSON)); err != nil {
			discard()
			return false, noop, nil, err
		}
		staged = append(staged, hooksPath)
	}

	excludesPath, err := writeGitExcludes(createdAgents, len(chunks) > 0, canStageHooks)
	if err != nil {
		discard()
		return false, noop, nil, err
	}

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			for _, path := range staged {
				_ = os.Remove(path)
			}
			if createdRules {
				removeDirIfEmpty(rulesDir)
			}
			if createdAgents {
				removeDirIfEmpty(agentsDir)
			}
			_ = os.Remove(excludesPath)
		})
	}
	return canStageHooks, cleanup, gitExcludesEnv(baseEnv, excludesPath), nil
}

// writeRuleChunk publishes one rules file atomically with private permissions.
func writeRuleChunk(path, content string) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".baton-rules-*")
	if err != nil {
		return fmt.Errorf("create antigravity rules file: %w", err)
	}
	tempPath := temp.Name()
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("secure antigravity rules file: %w", err)
	}
	if _, err := temp.WriteString(content); err != nil {
		temp.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("write antigravity rules file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("sync antigravity rules file: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("close antigravity rules file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("publish antigravity rules file: %w", err)
	}
	return nil
}

// writeGitExcludes creates the temporary excludes file that hides staged rules
// and hooks from Git. The whole .agents directory is excluded when staging created it.
func writeGitExcludes(createdAgents, hasRules, hasHooks bool) (string, error) {
	temp, err := os.CreateTemp("", "baton-agent-excludes-*")
	if err != nil {
		return "", fmt.Errorf("create git excludes file: %w", err)
	}
	path := temp.Name()
	var content strings.Builder
	if createdAgents {
		content.WriteString(antigravityAgentsDir + "/\n")
	}
	if hasRules {
		content.WriteString(antigravityRuleExplain + "\n")
	}
	if hasHooks {
		content.WriteString(antigravityHooksRel + "\n")
	}
	if _, err := temp.WriteString(content.String()); err != nil {
		temp.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("write git excludes file: %w", err)
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("secure git excludes file: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("close git excludes file: %w", err)
	}
	return path, nil
}

// gitExcludesEnv returns the GIT_CONFIG_* variables that add excludesPath as
// core.excludesFile, keeping any configuration already supplied by the caller
// or the daemon environment.
func gitExcludesEnv(baseEnv map[string]string, excludesPath string) map[string]string {
	index := nextGitConfigIndex(baseEnv)
	return map[string]string{
		"GIT_CONFIG_COUNT":                         strconv.Itoa(index + 1),
		fmt.Sprintf("GIT_CONFIG_KEY_%d", index):   "core.excludesFile",
		fmt.Sprintf("GIT_CONFIG_VALUE_%d", index): excludesPath,
	}
}

// nextGitConfigIndex returns the first free GIT_CONFIG_<n> slot, honouring the
// count and any keys already present in baseEnv or the process environment.
func nextGitConfigIndex(baseEnv map[string]string) int {
	index := gitConfigCount(baseEnv)
	for _, source := range []func(string) (string, bool){lookup(baseEnv), os.LookupEnv} {
		for n := 0; ; n++ {
			key := fmt.Sprintf("GIT_CONFIG_KEY_%d", n)
			if _, ok := source(key); !ok {
				break
			}
			if n >= index {
				index = n + 1
			}
		}
	}
	return index
}

func lookup(baseEnv map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := baseEnv[key]
		return value, ok
	}
}

// gitConfigCount reports the GIT_CONFIG_COUNT the agent environment already has.
func gitConfigCount(baseEnv map[string]string) int {
	for _, source := range []func(string) (string, bool){lookup(baseEnv), os.LookupEnv} {
		value, ok := source("GIT_CONFIG_COUNT")
		if !ok {
			continue
		}
		count, err := strconv.Atoi(strings.TrimSpace(value))
		if err == nil && count > 0 {
			return count
		}
		return 0
	}
	return 0
}

// isDirectory reports whether path exists as a directory.
func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// removeDirIfEmpty removes dir only when it holds no entries.
func removeDirIfEmpty(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
	if len(entries) == 0 {
		_ = os.Remove(dir)
	}
}
