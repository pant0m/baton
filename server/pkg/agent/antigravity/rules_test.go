//go:build unix

package antigravity

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
)

func TestSplitRuntimeRulesMultiHeadingOver60KB(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("# Baton Runtime Rules\n\nIntroductory instructions.\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "\n## Section %02d — Governance & Architecture\n\n", i)
		for p := 1; p <= 8; p++ {
			fmt.Fprintf(&b, "Paragraph %d.%d: %s\n\n", i, p, strings.Repeat("enforce deterministic verification and clean boundaries; ", 4))
		}
	}
	input := b.String()
	if len(input) <= 60_000 {
		t.Fatalf("test fixture too small: %d bytes, want > 60KB", len(input))
	}

	chunks := SplitRuntimeRules(input, 0)
	if len(chunks) < 3 {
		t.Fatalf("got %d chunks for %d bytes, want >= 3", len(chunks), len(input))
	}
	for i, chunk := range chunks {
		if len(chunk) > antigravityRuleChunkBytes {
			t.Fatalf("chunk %d size = %d, exceeds %d", i, len(chunk), antigravityRuleChunkBytes)
		}
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk %d is not valid UTF-8", i)
		}
		if i > 0 && !strings.HasPrefix(chunk, "## ") {
			t.Fatalf("chunk %d did not split cleanly before a Markdown heading: prefix=%q", i, chunk[:min(32, len(chunk))])
		}
	}
	if got := strings.Join(chunks, ""); got != input {
		t.Fatalf("reconstructed rules differed in length: got %d, want %d", len(got), len(input))
	}
}

func TestSplitRuntimeRulesOversizedSingleCJKLineIsRuneSafe(t *testing.T) {
	t.Parallel()
	// 9,000 CJK runes * 3 bytes/rune = 27,000 bytes on a single line with no newlines.
	singleLine := strings.Repeat("测", 9_000)
	if len(singleLine) <= 25_000 {
		t.Fatalf("fixture length = %d, want > 25KB", len(singleLine))
	}

	chunks := SplitRuntimeRules(singleLine, antigravityRuleChunkBytes)
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	for i, chunk := range chunks {
		if len(chunk) > antigravityRuleChunkBytes {
			t.Fatalf("chunk %d size = %d, exceeds %d", i, len(chunk), antigravityRuleChunkBytes)
		}
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk %d contains split UTF-8 rune", i)
		}
		if len(chunk)%3 != 0 {
			t.Fatalf("chunk %d byte length %d is not a multiple of 3-byte CJK runes", i, len(chunk))
		}
	}
	if strings.Join(chunks, "") != singleLine {
		t.Fatal("concatenated CJK chunks did not match original")
	}
}

func runGitInTest(t *testing.T, dir string, extraEnv map[string]string, args ...string) string {
	t.Helper()
	env := os.Environ()
	env = mergeEnv(env, extraEnv)
	out, stderr, err := cliproc.Run(t.Context(), cliproc.Command{
		Binary:      "git",
		Args:        args,
		Dir:         dir,
		Env:         env,
		Timeout:     10 * time.Second,
		StdoutLimit: 16384,
		StderrLimit: 16384,
	})
	if err != nil {
		t.Fatalf("git %v failed: %v (stderr: %s)", args, err, stderr)
	}
	return string(out)
}

func TestStageAntigravityRulesKeepsGitRepoCleanAndRemovesOnCleanup(t *testing.T) {
	t.Parallel()
	repoDir := t.TempDir()
	runGitInTest(t, repoDir, nil, "init")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repoDir, nil, "-c", "user.name=Test", "-c", "user.email=test@example.com", "add", "README.md")
	runGitInTest(t, repoDir, nil, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "init")

	bigPrompt := "# Part 1\n" + strings.Repeat("Rule line for Antigravity context.\n", 800) +
		"\n## Part 2\n" + strings.Repeat("More governance rules.\n", 900)
	baseEnv := map[string]string{
		"GIT_CONFIG_COUNT":   "1",
		"GIT_CONFIG_KEY_0":   "advice.detachedHead",
		"GIT_CONFIG_VALUE_0": "false",
	}

	cleanup, extraEnv, err := StageAntigravityRules(repoDir, bigPrompt, baseEnv)
	if err != nil {
		t.Fatalf("StageAntigravityRules error: %v", err)
	}
	defer cleanup()

	if extraEnv["GIT_CONFIG_COUNT"] != "2" || extraEnv["GIT_CONFIG_KEY_1"] != "core.excludesFile" {
		t.Fatalf("unexpected extraEnv slot allocation: %+v", extraEnv)
	}
	excludesPath := extraEnv["GIT_CONFIG_VALUE_1"]
	if excludesPath == "" {
		t.Fatal("missing excludes file path")
	}

	// Verify staged files exist and obey <= 22,000 byte limit.
	rulesDir := filepath.Join(repoDir, ".agents", "rules")
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		t.Fatalf("read staged rules dir: %v", err)
	}
	if len(entries) < 2 {
		t.Fatalf("expected multiple staged rule files, got %d", len(entries))
	}
	var combined strings.Builder
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(rulesDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > antigravityRuleChunkBytes {
			t.Fatalf("%s size = %d, exceeds %d", entry.Name(), len(data), antigravityRuleChunkBytes)
		}
		combined.Write(data)
	}
	if combined.String() != bigPrompt {
		t.Fatal("staged chunks did not reconstruct systemPrompt")
	}

	// Verify `git status --porcelain` is completely empty when GIT_CONFIG_* env is active.
	combinedGitEnv := map[string]string{
		"GIT_CONFIG_KEY_0":   baseEnv["GIT_CONFIG_KEY_0"],
		"GIT_CONFIG_VALUE_0": baseEnv["GIT_CONFIG_VALUE_0"],
	}
	for k, v := range extraEnv {
		combinedGitEnv[k] = v
	}
	status := runGitInTest(t, repoDir, combinedGitEnv, "status", "--porcelain")
	if status != "" {
		t.Fatalf("git status --porcelain was dirty while staged: %q", status)
	}

	// Verify cleanup removes staged files, created directories, and temp excludes file, and is idempotent.
	cleanup()
	cleanup()

	if _, err := os.Stat(filepath.Join(repoDir, ".agents")); !os.IsNotExist(err) {
		t.Fatalf(".agents directory survived cleanup: %v", err)
	}
	if _, err := os.Stat(excludesPath); !os.IsNotExist(err) {
		t.Fatalf("excludes file survived cleanup: %v", err)
	}
	if after := runGitInTest(t, repoDir, nil, "status", "--porcelain"); after != "" {
		t.Fatalf("git status --porcelain dirty after cleanup: %q", after)
	}
}

func TestStartStagesAntigravityRulesWithoutDirtyingGitOrDuplicatingPrompt(t *testing.T) {
	t.Parallel()
	repoDir := t.TempDir()
	runGitInTest(t, repoDir, nil, "init")
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repoDir, nil, "-c", "user.name=Test", "-c", "user.email=test@example.com", "add", "main.go")
	runGitInTest(t, repoDir, nil, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "init")

	argsOut := filepath.Join(t.TempDir(), "args.txt")
	statusOut := filepath.Join(t.TempDir(), "git-status.txt")
	chunksOut := filepath.Join(t.TempDir(), "chunks.txt")

	binary := writeFakeCLI(t, `
printf '%s\n' "$@" > "`+argsOut+`"
git status --porcelain > "`+statusOut+`"
ls .agents/rules/baton-runtime-*.md > "`+chunksOut+`"
cat .agents/rules/baton-runtime-01.md > "`+chunksOut+`.first"
cat <<'JSON'
{"event":"init","conversation_id":"conv-rules","init":{"model":"gemini-4-neon-high"}}
{"event":"result","result":{"conversation_id":"conv-rules","status":"SUCCESS","response":"clean","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}
JSON
`)

	sysPrompt := "# System Governance\nSecret token: my-super-secret\n\n## Details\n" + strings.Repeat("Follow architectural rules.\n", 1200)
	session, err := Adapter{BinaryPath: binary}.Start(t.Context(), agent.RunOptions{
		WorkDir:      repoDir,
		Prompt:       "Implement feature",
		SystemPrompt: sysPrompt,
		EnvVars:      map[string]string{"CUSTOM_SECRET": "my-super-secret"},
		Timeout:      10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cliproc.Drain(session)
	if err != nil || res.Outcome != "completed" {
		t.Fatalf("Drain = %+v, %v", res, err)
	}

	gotStatus, err := os.ReadFile(statusOut)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotStatus) != "" {
		t.Fatalf("git status inside Antigravity child was not empty: %q", gotStatus)
	}

	gotChunks, err := os.ReadFile(chunksOut)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(gotChunks)), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected >= 2 staged rule files during run, got %v", lines)
	}
	firstChunk, err := os.ReadFile(chunksOut + ".first")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(firstChunk), "my-super-secret") || !strings.Contains(string(firstChunk), "[REDACTED]") {
		t.Fatalf("staged rule file did not redact secret: %q", firstChunk[:min(120, len(firstChunk))])
	}

	gotArgs, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gotArgs), "<agent_instructions>") {
		t.Fatalf("expected staged rules to replace inline <agent_instructions> in --print argv")
	}
	if !strings.Contains(string(gotArgs), "--print=Implement feature") {
		t.Fatalf("expected user prompt in --print=, got:\n%s", gotArgs)
	}

	if _, err := os.Stat(filepath.Join(repoDir, ".agents")); !os.IsNotExist(err) {
		t.Fatalf(".agents survived session cleanup: %v", err)
	}
}
