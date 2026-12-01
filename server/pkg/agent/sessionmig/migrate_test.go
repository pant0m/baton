package sessionmig

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestEnsureClaudeSessionMigratesAcrossWorktrees(t *testing.T) {
	configDir := resolvedTempDir(t)
	oldWorkDir := filepath.Join(resolvedTempDir(t), "wt-turn-1")
	newWorkDir := filepath.Join(resolvedTempDir(t), "wt-turn-2")
	if err := os.MkdirAll(oldWorkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newWorkDir, 0o700); err != nil {
		t.Fatal(err)
	}

	sessionID := "sess-claude-001"
	oldProjDir := filepath.Join(configDir, "projects", encodeClaudeProjectDir(oldWorkDir))
	if err := os.MkdirAll(oldProjDir, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := "{\"type\":\"user\",\"message\":\"hello — 你好 🚀\"}\n{\"type\":\"assistant\",\"message\":\"world\"}\n"
	oldFile := filepath.Join(oldProjDir, sessionID+".jsonl")
	if err := os.WriteFile(oldFile, []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}

	copied, err := EnsureClaudeSession(configDir, sessionID, newWorkDir)
	if err != nil {
		t.Fatalf("EnsureClaudeSession error = %v", err)
	}
	if !copied {
		t.Fatal("EnsureClaudeSession reported copied=false, want true")
	}

	newFile := filepath.Join(configDir, "projects", encodeClaudeProjectDir(newWorkDir), sessionID+".jsonl")
	got, err := os.ReadFile(newFile)
	if err != nil {
		t.Fatalf("read migrated transcript: %v", err)
	}
	if string(got) != transcript {
		t.Fatalf("migrated content = %q, want %q", got, transcript)
	}
	info, err := os.Stat(newFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("migrated file mode = %o, want 0600", info.Mode().Perm())
	}

	// Subsequent call when already present is a no-op and preserves local appends.
	updated := transcript + "{\"type\":\"assistant\",\"message\":\"turn 2\"}\n"
	if err := os.WriteFile(newFile, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	copiedAgain, err := EnsureClaudeSession(configDir, sessionID, newWorkDir)
	if err != nil {
		t.Fatalf("second EnsureClaudeSession error = %v", err)
	}
	if copiedAgain {
		t.Fatal("second EnsureClaudeSession reported copied=true when already present")
	}
	after, err := os.ReadFile(newFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != updated {
		t.Fatalf("existing target transcript was overwritten: %q", after)
	}
}

func TestEnsureClaudeSessionSelectsNewestSourceAndRejectsTraversal(t *testing.T) {
	configDir := resolvedTempDir(t)
	olderDir := filepath.Join(configDir, "projects", "-tmp-older")
	newerDir := filepath.Join(configDir, "projects", "-tmp-newer")
	if err := os.MkdirAll(olderDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionID := "sess-multi"
	olderPath := filepath.Join(olderDir, sessionID+".jsonl")
	newerPath := filepath.Join(newerDir, sessionID+".jsonl")
	if err := os.WriteFile(olderPath, []byte("older\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newerPath, []byte("newer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(olderPath, past, past); err != nil {
		t.Fatal(err)
	}

	targetWork := resolvedTempDir(t)
	copied, err := EnsureClaudeSession(configDir, sessionID, targetWork)
	if err != nil || !copied {
		t.Fatalf("EnsureClaudeSession = %v, %v", copied, err)
	}
	targetFile := filepath.Join(configDir, "projects", encodeClaudeProjectDir(targetWork), sessionID+".jsonl")
	got, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "newer\n" {
		t.Fatalf("selected %q, want newest transcript", got)
	}

	// Reject path traversal, empty IDs, separators, and control characters safely.
	for _, unsafeID := range []string{
		"", ".", "..", "../escape", "../../etc/passwd", `..\escape`, "sub/id", "bad\x00id", "bad\nid", "bad\x7fid",
	} {
		copied, err := EnsureClaudeSession(configDir, unsafeID, targetWork)
		if err != nil || copied {
			t.Fatalf("EnsureClaudeSession(%q) = %v, %v; want false, nil", unsafeID, copied, err)
		}
	}

	// Missing session is a clean no-op.
	copied, err = EnsureClaudeSession(configDir, "nonexistent-session", targetWork)
	if err != nil || copied {
		t.Fatalf("missing session = %v, %v; want false, nil", copied, err)
	}
}

func TestEnsurePiSessionMigratesNestedDirAndPreservesBodyByteForByte(t *testing.T) {
	piAgentDir := resolvedTempDir(t)
	oldWorkDir := filepath.Join(resolvedTempDir(t), "repo-wt-1")
	newWorkDir := filepath.Join(resolvedTempDir(t), "repo-wt-2")
	if err := os.MkdirAll(oldWorkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newWorkDir, 0o700); err != nil {
		t.Fatal(err)
	}

	sessionID := "pi-sess-99"
	oldBucket := filepath.Join(piAgentDir, "sessions", "--"+encodePiCwd(oldWorkDir)+"--")
	if err := os.MkdirAll(oldBucket, 0o700); err != nil {
		t.Fatal(err)
	}
	fileName := "2026-12-01T10-00-00-000Z_" + sessionID + ".jsonl"
	sourcePath := filepath.Join(oldBucket, fileName)

	// Header with intentional spacing/field order, followed by multi-KB Unicode/CJK/escaped lines.
	headerLine := `{"type": "session", "version": 3, "id": "` + sessionID + `", "cwd": ` + mustJSON(t, oldWorkDir) + `, "extra": "keep\u0026me"}` + "\n"
	largeChunk := strings.Repeat("多字节UTF-8内容🔥alpha-beta-gamma\\n\"quoted\" ", 450) // >20 KB
	tailBytes := []byte(
		`{"type":"message","role":"user","text":"first line — こんにちは世界"}` + "\n" +
			`{"type":"message","role":"assistant","cwd":"/must/not/change/body/cwd","payload":"` + largeChunk + `"}` + "\n" +
			`{"type":"tool_result","raw":"trailing line without final newline? no, keep exact bytes: café ∑ ∆"}` + "\n",
	)
	if err := os.WriteFile(sourcePath, append([]byte(headerLine), tailBytes...), 0o644); err != nil {
		t.Fatal(err)
	}

	targetPath, migrated, err := EnsurePiSession(piAgentDir, sessionID, newWorkDir)
	if err != nil {
		t.Fatalf("EnsurePiSession error = %v", err)
	}
	if !migrated {
		t.Fatal("EnsurePiSession reported migrated=false, want true")
	}
	wantDir := filepath.Join(piAgentDir, "sessions", "--"+encodePiCwd(newWorkDir)+"--")
	wantPath := filepath.Join(wantDir, fileName)
	if targetPath != wantPath {
		t.Fatalf("targetPath = %q, want %q", targetPath, wantPath)
	}

	info, err := os.Stat(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", info.Mode().Perm())
	}

	raw, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	nl := bytes.IndexByte(raw, '\n')
	if nl < 0 {
		t.Fatal("migrated transcript missing header newline")
	}
	gotHeader, gotBody := raw[:nl], raw[nl+1:]

	wantHeader := `{"type": "session", "version": 3, "id": "` + sessionID + `", "cwd": ` + mustJSON(t, newWorkDir) + `, "extra": "keep\u0026me"}`
	if string(gotHeader) != wantHeader {
		t.Fatalf("rewritten header:\n got: %s\nwant: %s", gotHeader, wantHeader)
	}
	if !bytes.Equal(gotBody, tailBytes) {
		t.Fatalf("subsequent JSONL lines were altered (got %d bytes, want %d bytes)", len(gotBody), len(tailBytes))
	}

	// Calling EnsurePiSession again for the same workDir is a no-op.
	againPath, migratedAgain, err := EnsurePiSession(piAgentDir, sessionID, newWorkDir)
	if err != nil || migratedAgain || againPath != wantPath {
		t.Fatalf("second EnsurePiSession = (%q, %v, %v), want (%q, false, nil)", againPath, migratedAgain, err, wantPath)
	}
}

func TestEnsurePiSessionFlatSessionDirAndConcurrentSafety(t *testing.T) {
	sessionDir := resolvedTempDir(t)
	oldWork := resolvedTempDir(t)
	newWork := resolvedTempDir(t)

	sessionID := "flat-sess-1"
	flatFile := filepath.Join(sessionDir, "2026-12-01_"+sessionID+".jsonl")
	// Include a missing-"cwd" header case or old-cwd header, plus an unrelated broken file to ensure resilience.
	if err := os.WriteFile(filepath.Join(sessionDir, "unrelated.jsonl"), []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	body := "{\"type\":\"message\",\"content\":\"concurrent payload 🧬\"}\n"
	initial := `{"type":"session","id":"` + sessionID + `","cwd":` + mustJSON(t, oldWork) + `}` + "\n" + body
	if err := os.WriteFile(flatFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	const workers = 16
	var wg sync.WaitGroup
	paths := make([]string, workers)
	errs := make([]error, workers)
	migratedCount := 0
	var mu sync.Mutex

	start := make(chan struct{})
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			p, m, err := EnsurePiSession(sessionDir, sessionID, newWork)
			paths[idx] = p
			errs[idx] = err
			if m {
				mu.Lock()
				migratedCount++
				mu.Unlock()
			}
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d error: %v", i, err)
		}
		if paths[i] != flatFile {
			t.Fatalf("worker %d path = %q, want %q", i, paths[i], flatFile)
		}
	}
	if migratedCount != 1 {
		t.Fatalf("migratedCount = %d across concurrent callers, want exactly 1", migratedCount)
	}

	// Verify no temporary files remain and content is intact.
	entries, err := os.ReadDir(sessionDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".baton-session-") {
			t.Fatalf("leftover temporary file: %s", e.Name())
		}
	}
	finalBytes, err := os.ReadFile(flatFile)
	if err != nil {
		t.Fatal(err)
	}
	wantFinal := `{"type":"session","id":"` + sessionID + `","cwd":` + mustJSON(t, newWork) + `}` + "\n" + body
	if string(finalBytes) != wantFinal {
		t.Fatalf("final flat session content = %q, want %q", finalBytes, wantFinal)
	}

	// Reject path traversal IDs.
	for _, bad := range []string{"", ".", "..", "../escape", "dir/id"} {
		if p, m, err := EnsurePiSession(sessionDir, bad, newWork); p != "" || m || err != nil {
			t.Fatalf("EnsurePiSession(%q) = (%q, %v, %v), want empty no-op", bad, p, m, err)
		}
	}
}

func TestRewritePiSessionHeaderInsertsMissingCwd(t *testing.T) {
	got, err := rewritePiSessionHeader([]byte(`{"type":"session","id":"s1"}`), "/workspace/new")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"type":"session","id":"s1","cwd":"/workspace/new"}` {
		t.Fatalf("rewritten = %s", got)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
