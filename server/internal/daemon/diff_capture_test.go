package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func initDiffTestRepo(t *testing.T) (repoDir, baseCommit string, runner gitRunner) {
	t.Helper()
	ctx := t.Context()
	runner = localGit(WorkspaceConfig{AllowFileGitURLs: true})
	var err error
	repoDir, err = canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mustGit := func(args ...string) string {
		t.Helper()
		out, err := runner.Combined(ctx, repoDir, args...)
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
		return strings.TrimSpace(out)
	}
	mustGit("init", "-b", "main")
	mustGit("config", "user.name", "Test User")
	mustGit("config", "user.email", "test@example.com")

	writeDiffRepoFile(t, repoDir, "modify.go", "package demo\n\nfunc Hello() string {\n\treturn \"old\"\n}\n")
	writeDiffRepoFile(t, repoDir, "delete.txt", "line one\nline two\n")
	writeDiffRepoFile(t, repoDir, "rename_src.txt", "keep alpha\nkeep beta\nkeep gamma\n")

	mustGit("add", "-A")
	mustGit("commit", "-m", "initial commit")
	baseCommit = mustGit("rev-parse", "--verify", "HEAD")
	return repoDir, baseCommit, runner
}

func writeDiffRepoFile(t *testing.T, repoDir, rel, content string) {
	t.Helper()
	full := filepath.Join(repoDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func gitCommitAllTest(t *testing.T, runner gitRunner, repoDir, msg string) string {
	t.Helper()
	ctx := t.Context()
	if out, err := runner.Combined(ctx, repoDir, "add", "-A"); err != nil {
		t.Fatalf("git add -A: %s: %v", out, err)
	}
	if out, err := runner.Combined(ctx, repoDir, "commit", "-m", msg); err != nil {
		t.Fatalf("git commit: %s: %v", out, err)
	}
	sha, err := runner.Output(ctx, repoDir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD: %v", err)
	}
	return sha
}

func TestCaptureWorktreeRunDiffStatsPatchAndExclusions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repoDir, baseCommit, runner := initDiffTestRepo(t)

	// Zero changes returns ok=false cleanly.
	emptyReq, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseCommit, "main")
	if err != nil {
		t.Fatalf("captureWorktreeRunDiff(no changes) error = %v", err)
	}
	if hasDiff || len(emptyReq.Files) != 0 {
		t.Fatalf("expected no diff, got hasDiff=%v req=%+v", hasDiff, emptyReq)
	}

	// Apply real changes: add, modify, delete, rename, and binary file.
	writeDiffRepoFile(t, repoDir, "added.go", "package demo\n\nfunc Added() int { return 42 }\n")
	writeDiffRepoFile(t, repoDir, "modify.go", "package demo\n\nfunc Hello() string {\n\treturn \"new\"\n}\n// extra\n")
	if err := os.Remove(filepath.Join(repoDir, "delete.txt")); err != nil {
		t.Fatal(err)
	}
	if out, err := runner.Combined(ctx, repoDir, "mv", "rename_src.txt", "rename_dst.txt"); err != nil {
		t.Fatalf("git mv: %s: %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "asset.bin"), []byte{0x00, 0x01, 0x02, 0xff, 0x00, 'b', 'i', 'n'}, 0600); err != nil {
		t.Fatal(err)
	}

	// Also add excluded vendor, node_modules, and every lockfile (including one containing a fake secret).
	excludedSecret := "ghp_" + "0123456789abcdefghijklmnopqrstuvwxyzAB"
	excludedFiles := []string{
		"vendor/github.com/pkg/foo.go",
		"services/api/vendor/bar.go",
		"node_modules/left-pad/index.js",
		"apps/web/node_modules/react/index.js",
		"pnpm-lock.yaml",
		"apps/web/pnpm-lock.yaml",
		"package-lock.json",
		"yarn.lock",
		"go.sum",
		"server/go.sum",
		"Cargo.lock",
		"composer.lock",
		"Gemfile.lock",
		"poetry.lock",
		"uv.lock",
	}
	for _, rel := range excludedFiles {
		writeDiffRepoFile(t, repoDir, rel, "excluded content "+excludedSecret+"\n")
	}

	headCommit := gitCommitAllTest(t, runner, repoDir, "feature changes with lockfiles")

	req, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseCommit, "main")
	if err != nil {
		t.Fatalf("captureWorktreeRunDiff error = %v", err)
	}
	if !hasDiff {
		t.Fatal("expected hasDiff=true")
	}
	if req.BaseSHA != baseCommit || req.HeadSHA != headCommit || req.BranchName != "main" {
		t.Fatalf("metadata mismatch: base=%q head=%q branch=%q", req.BaseSHA, req.HeadSHA, req.BranchName)
	}
	if req.Truncated || req.SecretRedacted {
		t.Fatalf("expected Truncated=false SecretRedacted=false, got truncated=%v secretRedacted=%v", req.Truncated, req.SecretRedacted)
	}

	byPath := make(map[string]protocol.RunDiffFile, len(req.Files))
	for _, f := range req.Files {
		byPath[f.Path] = f
	}
	wantFiles := map[string]protocol.RunDiffFile{
		"added.go":       {Path: "added.go", Status: "A", Additions: 3, Deletions: 0},
		"asset.bin":      {Path: "asset.bin", Status: "A", Additions: 0, Deletions: 0, Binary: true},
		"delete.txt":     {Path: "delete.txt", Status: "D", Additions: 0, Deletions: 2},
		"modify.go":      {Path: "modify.go", Status: "M", Additions: 2, Deletions: 1},
		"rename_dst.txt": {Path: "rename_dst.txt", Status: "R", Additions: 0, Deletions: 0},
	}
	if len(req.Files) != len(wantFiles) {
		t.Fatalf("files = %+v, want %d files", req.Files, len(wantFiles))
	}
	for p, want := range wantFiles {
		got, ok := byPath[p]
		if !ok {
			t.Fatalf("missing file %q in %+v", p, req.Files)
		}
		if got != want {
			t.Errorf("file %q = %+v, want %+v", p, got, want)
		}
	}
	if req.TotalAdditions != 5 || req.TotalDeletions != 3 {
		t.Fatalf("totals = +%d/-%d, want +5/-3", req.TotalAdditions, req.TotalDeletions)
	}
	if !strings.Contains(req.PatchText, "diff --git a/added.go b/added.go") ||
		!strings.Contains(req.PatchText, "+func Added() int { return 42 }") ||
		!strings.Contains(req.PatchText, "diff --git a/modify.go b/modify.go") {
		t.Fatalf("patch missing expected hunks:\n%s", req.PatchText)
	}
	for _, excluded := range excludedFiles {
		if strings.Contains(req.PatchText, excluded) {
			t.Fatalf("excluded path %q leaked into PatchText", excluded)
		}
	}
}

func TestCaptureWorktreeRunDiffOnlyExcludedFilesReturnsNoDiff(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repoDir, baseCommit, runner := initDiffTestRepo(t)

	writeDiffRepoFile(t, repoDir, "pnpm-lock.yaml", "lockfileVersion: '9.0'\n")
	writeDiffRepoFile(t, repoDir, "go.sum", "example.com/mod v1.0.0 h1:abc=\n")
	writeDiffRepoFile(t, repoDir, "vendor/dep/dep.go", "package dep\n")
	writeDiffRepoFile(t, repoDir, "node_modules/pkg/index.js", "module.exports = 1;\n")
	gitCommitAllTest(t, runner, repoDir, "only excluded files")

	req, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseCommit, "main")
	if err != nil {
		t.Fatalf("captureWorktreeRunDiff error = %v", err)
	}
	if hasDiff || len(req.Files) != 0 || req.PatchText != "" {
		t.Fatalf("expected hasDiff=false when only excluded files changed, got hasDiff=%v req=%+v", hasDiff, req)
	}
}

func TestCaptureWorktreeRunDiffUncommittedAndCrossBranchIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repoDir, baseCommit, runner := initDiffTestRepo(t)

	// Create a separate feature branch with a committed change, then return to main.
	if out, err := runner.Combined(ctx, repoDir, "checkout", "-b", "baton/builder/bat-1"); err != nil {
		t.Fatalf("checkout -b: %s: %v", out, err)
	}
	writeDiffRepoFile(t, repoDir, "branch_only.go", "package demo\n\nconst BranchOnly = true\n")
	branchTip := gitCommitAllTest(t, runner, repoDir, "branch work")
	if out, err := runner.Combined(ctx, repoDir, "checkout", "main"); err != nil {
		t.Fatalf("checkout main: %s: %v", out, err)
	}

	// Make uncommitted edits on main (staged + unstaged).
	writeDiffRepoFile(t, repoDir, "modify.go", "package demo\n\nfunc Hello() string {\n\treturn \"dirty-main\"\n}\n")
	writeDiffRepoFile(t, repoDir, "staged_main.txt", "staged on main\n")
	if out, err := runner.Combined(ctx, repoDir, "add", "staged_main.txt"); err != nil {
		t.Fatalf("git add staged_main.txt: %s: %v", out, err)
	}

	// 1. Capturing the finalized feature branch must NOT pick up dirty changes from main.
	branchReq, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseCommit, "baton/builder/bat-1")
	if err != nil {
		t.Fatalf("capture branch diff error = %v", err)
	}
	if !hasDiff {
		t.Fatal("expected branch diff")
	}
	if branchReq.HeadSHA != branchTip || branchReq.BranchName != "baton/builder/bat-1" {
		t.Fatalf("branch metadata = %+v, want head=%s", branchReq, branchTip)
	}
	if len(branchReq.Files) != 1 || branchReq.Files[0].Path != "branch_only.go" {
		t.Fatalf("branch diff files = %+v, want only branch_only.go", branchReq.Files)
	}

	// 2. Capturing the checked-out branch ("main") DOES include uncommitted tracked & staged changes.
	dirtyReq, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseCommit, "main")
	if err != nil {
		t.Fatalf("capture uncommitted diff error = %v", err)
	}
	if !hasDiff {
		t.Fatal("expected uncommitted diff on main")
	}
	var gotPaths []string
	for _, f := range dirtyReq.Files {
		gotPaths = append(gotPaths, f.Path)
	}
	slices.Sort(gotPaths)
	if !slices.Equal(gotPaths, []string{"modify.go", "staged_main.txt"}) {
		t.Fatalf("uncommitted diff paths = %v, want [modify.go staged_main.txt]", gotPaths)
	}
	if !strings.Contains(dirtyReq.PatchText, "dirty-main") || !strings.Contains(dirtyReq.PatchText, "staged on main") {
		t.Fatalf("uncommitted patch missing expected edits:\n%s", dirtyReq.PatchText)
	}
}

func TestCaptureWorktreeRunDiffTruncationPreservesUTF8(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("multiline UTF-8 snaps to line boundary", func(t *testing.T) {
		repoDir, baseCommit, runner := initDiffTestRepo(t)
		// Build > 300 KiB of multi-byte UTF-8 lines so the 256 KiB cap hits mid-file.
		line := "你好世界-diff-line-with-utf8-🚀-" + strings.Repeat("汉", 25) + "\n"
		var b strings.Builder
		for b.Len() < 320<<10 {
			b.WriteString(line)
		}
		writeDiffRepoFile(t, repoDir, "large_utf8.txt", b.String())
		gitCommitAllTest(t, runner, repoDir, "add large utf8 file")

		req, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseCommit, "main")
		if err != nil {
			t.Fatalf("captureWorktreeRunDiff error = %v", err)
		}
		if !hasDiff {
			t.Fatal("expected hasDiff=true")
		}
		if !req.Truncated {
			t.Fatal("expected Truncated=true for >256 KiB patch")
		}
		if req.SecretRedacted {
			t.Fatal("expected SecretRedacted=false")
		}
		if len(req.PatchText) == 0 || len(req.PatchText) > protocol.MaxRunDiffPatchBytes {
			t.Fatalf("len(PatchText) = %d, want (0, %d]", len(req.PatchText), protocol.MaxRunDiffPatchBytes)
		}
		if !utf8.ValidString(req.PatchText) {
			t.Fatal("truncated PatchText is not valid UTF-8")
		}
		if !strings.HasSuffix(req.PatchText, "\n") {
			t.Fatal("expected multiline truncated patch to end cleanly on a line boundary")
		}
	})

	t.Run("single giant UTF-8 line snaps cleanly to rune boundary", func(t *testing.T) {
		// 3-byte UTF-8 runes exceeding MaxRunDiffPatchBytes on a single line.
		giant := strings.Repeat("中", (protocol.MaxRunDiffPatchBytes/3)+100)
		trimmed, truncated := truncatePatchUTF8(giant, protocol.MaxRunDiffPatchBytes)
		if !truncated {
			t.Fatal("expected truncated=true")
		}
		if len(trimmed) > protocol.MaxRunDiffPatchBytes {
			t.Fatalf("len(trimmed) = %d, exceeds %d", len(trimmed), protocol.MaxRunDiffPatchBytes)
		}
		if !utf8.ValidString(trimmed) {
			t.Fatal("truncated single line broke UTF-8 rune boundary")
		}
		// 262144 bytes / 3 bytes per rune = 87381 runes = 262143 bytes.
		if len(trimmed) != (protocol.MaxRunDiffPatchBytes/3)*3 {
			t.Fatalf("len(trimmed) = %d, want %d", len(trimmed), (protocol.MaxRunDiffPatchBytes/3)*3)
		}
	})
}

func TestCaptureWorktreeRunDiffSecretRedaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repoDir, baseCommit, runner := initDiffTestRepo(t)

	leakedKey := "sk-" + "live_SuperSecretCredentialValue123456"
	writeDiffRepoFile(t, repoDir, "secrets.go", "package demo\n\nconst APIKey = \""+leakedKey+"\"\n")
	headCommit := gitCommitAllTest(t, runner, repoDir, "accidentally commit secret")

	req, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseCommit, "main")
	if err != nil {
		t.Fatalf("captureWorktreeRunDiff error = %v", err)
	}
	if !hasDiff {
		t.Fatal("expected hasDiff=true")
	}
	if !req.SecretRedacted {
		t.Fatal("expected SecretRedacted=true")
	}
	if req.PatchText != "" {
		t.Fatalf("expected empty PatchText when secret detected, got %d bytes", len(req.PatchText))
	}
	if req.Truncated {
		t.Fatal("expected Truncated=false when patch is secret-redacted")
	}
	if req.BaseSHA != baseCommit || req.HeadSHA != headCommit || req.BranchName != "main" {
		t.Fatalf("metadata lost on secret redaction: %+v", req)
	}
	if len(req.Files) != 1 || req.Files[0].Path != "secrets.go" || req.Files[0].Status != "A" {
		t.Fatalf("Files = %+v, want [secrets.go A]", req.Files)
	}
	if req.TotalAdditions != 3 || req.TotalDeletions != 0 {
		t.Fatalf("totals = +%d/-%d, want +3/-0", req.TotalAdditions, req.TotalDeletions)
	}
	rawJSON, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), leakedKey) {
		t.Fatal("serialized UploadRunDiffRequest leaked raw secret")
	}
}

func TestCaptureWorktreeRunDiffRedactsRemovedSecretsAndKnownRunSecrets(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("removed secret line in cleanup commit is still fail-closed redacted", func(t *testing.T) {
		repoDir, _, runner := initDiffTestRepo(t)
		oldSecret := "xoxb-" + "123456789012-123456789012-SecretSlackTokenValue"
		writeDiffRepoFile(t, repoDir, "cleanup.go", "package demo\n\nconst Slack = \""+oldSecret+"\"\n")
		baseWithSecret := gitCommitAllTest(t, runner, repoDir, "commit containing secret")

		writeDiffRepoFile(t, repoDir, "cleanup.go", "package demo\n\nconst Slack = \"\"\n")
		_ = gitCommitAllTest(t, runner, repoDir, "remove leaked secret")

		req, hasDiff, err := captureWorktreeRunDiff(ctx, runner, repoDir, baseWithSecret, "main")
		if err != nil {
			t.Fatalf("captureWorktreeRunDiff error = %v", err)
		}
		if !hasDiff || !req.SecretRedacted || req.PatchText != "" {
			t.Fatalf("expected removed secret to trigger SecretRedacted=true with empty patch, got %+v", req)
		}
	})

	t.Run("known run secret caught by runRedactor is fail-closed redacted", func(t *testing.T) {
		repoDir, baseCommit, runner := initDiffTestRepo(t)
		customSecret := "custom-internal-webhook-signing-value-99887766"
		writeDiffRepoFile(t, repoDir, "config.txt", "WEBHOOK_SIGNING="+customSecret+"\n")
		_ = gitCommitAllTest(t, runner, repoDir, "write custom secret")

		redactor := agent.NewRedactor(customSecret)
		req, hasDiff, err := captureWorktreeRunDiffWithRedactor(ctx, runner, repoDir, baseCommit, "main", redactor.RedactString)
		if err != nil {
			t.Fatalf("captureWorktreeRunDiffWithRedactor error = %v", err)
		}
		if !hasDiff || !req.SecretRedacted || req.PatchText != "" {
			t.Fatalf("expected runRedactor match to trigger SecretRedacted=true with empty patch, got %+v", req)
		}
	})

	t.Run("hunk lines starting with --- or +++ or @@ still get scanned for secrets", func(t *testing.T) {
		token := "sk-" + "ant-api03-HunkPrefixSecretValue1234567890"
		patch := strings.Join([]string{
			"diff --git a/notes.md b/notes.md",
			"index 1111111..2222222 100644",
			"--- a/notes.md",
			"+++ b/notes.md",
			"@@ -1,2 +1,2 @@",
			"--- " + token,
			"+++ clean",
		}, "\n")
		findings := ScanUploadedDiffForSecrets(patch)
		if len(findings) == 0 {
			t.Fatalf("expected secret on deleted '--- ' hunk line to be caught, got none")
		}
	})
}

func TestClientUploadRunDiffHTTPContract(t *testing.T) {
	t.Parallel()
	wsID, runID, runtimeID := uuid.New(), uuid.New(), uuid.New()

	var (
		gotMethod    string
		gotPath      string
		gotAuth      string
		gotWorkspace string
		gotPayload   protocol.UploadRunDiffRequest
		statusCode   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotWorkspace = r.Header.Get("X-Workspace-ID")
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(statusCode)
		if statusCode == http.StatusOK {
			_ = json.NewEncoder(w).Encode(protocol.UploadRunDiffResponse{
				RunID:          runID,
				FileCount:      len(gotPayload.Files),
				TotalAdditions: gotPayload.TotalAdditions,
				TotalDeletions: gotPayload.TotalDeletions,
			})
		} else if statusCode >= 400 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"code": "error", "message": "failed"},
			})
		}
	}))
	defer srv.Close()

	client, err := newClient(Config{
		APIURL:      srv.URL,
		PAT:         testPAT,
		WorkspaceID: wsID.String(),
	}, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	payload := protocol.UploadRunDiffRequest{
		RuntimeID:      runtimeID,
		Generation:     3,
		BaseSHA:        strings.Repeat("1", 40),
		HeadSHA:        strings.Repeat("2", 40),
		BranchName:     "baton/builder/bat-42",
		Files:          []protocol.RunDiffFile{{Path: "main.go", Status: "M", Additions: 4, Deletions: 1}},
		PatchText:      "diff --git a/main.go b/main.go\n",
		TotalAdditions: 4,
		TotalDeletions: 1,
	}

	statusCode = http.StatusOK
	if err := client.UploadRunDiff(t.Context(), runID, payload); err != nil {
		t.Fatalf("UploadRunDiff(200) error = %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/api/daemon/runs/"+runID.String()+"/diff" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer "+testPAT || gotWorkspace != wsID.String() {
		t.Fatalf("headers auth=%q ws=%q", gotAuth, gotWorkspace)
	}
	if gotPayload.RuntimeID != runtimeID || gotPayload.Generation != 3 ||
		gotPayload.BranchName != payload.BranchName || len(gotPayload.Files) != 1 ||
		gotPayload.PatchText != payload.PatchText {
		t.Fatalf("decoded payload mismatch: %+v", gotPayload)
	}

	statusCode = http.StatusNoContent
	if err := client.UploadRunDiff(t.Context(), runID, payload); err != nil {
		t.Fatalf("UploadRunDiff(204) error = %v", err)
	}

	statusCode = http.StatusNotFound
	if err := client.UploadRunDiff(t.Context(), runID, payload); err == nil {
		t.Fatal("expected error on 404")
	}

	statusCode = http.StatusInternalServerError
	if err := client.UploadRunDiff(t.Context(), runID, payload); err == nil {
		t.Fatal("expected error on 500")
	}
}

func TestDaemonPublishesTaskDeliveryAfterSuccessfulFinish(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		diffStatus  int
		wantFailure bool
		refused     bool
	}{
		{name: "cancelled by server after upload", diffStatus: http.StatusOK, refused: true},
		{name: "200 ok uploads before finish", diffStatus: http.StatusOK, wantFailure: false},
		{name: "404 rejects delivery", diffStatus: http.StatusNotFound, wantFailure: true},
		{name: "500 rejects delivery", diffStatus: http.StatusInternalServerError, wantFailure: true},
	}

	var engineKind string
	for _, e := range agent.Engines() {
		if !e.Capabilities.PrivateSessionStore {
			engineKind = e.Kind
			break
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, cloneDir := initBareAndCloneRepo(t, "acme", "diff-hook")
			browseRoot := filepath.Dir(cloneDir)
			dataDir, err := canonicalPath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}

			wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()

			var (
				mu           sync.Mutex
				callOrder    []string
				uploadedDiff *protocol.UploadRunDiffRequest
				finishedCh   = make(chan protocol.FinishRunRequest, 1)
			)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/start"):
					respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", StartedAt: time.Now()})
				case strings.HasSuffix(r.URL.Path, "/heartbeat"):
					respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(time.Minute)})
				case strings.HasSuffix(r.URL.Path, "/events"):
					in := readRequest[protocol.EventsBatchRequest](t, r)
					respond(t, w, protocol.EventsBatchResponse{Inserted: len(in.Events), AckedSeq: in.Events[len(in.Events)-1].Seq})
				case strings.HasSuffix(r.URL.Path, "/usage"),
					strings.HasSuffix(r.URL.Path, "/session"),
					strings.HasSuffix(r.URL.Path, "/directory-wait"):
					w.WriteHeader(http.StatusNoContent)
				case strings.HasSuffix(r.URL.Path, "/diff"):
					if r.Method != http.MethodPut {
						t.Errorf("diff method = %s, want PUT", r.Method)
					}
					in := readRequest[protocol.UploadRunDiffRequest](t, r)
					mu.Lock()
					callOrder = append(callOrder, "diff")
					copyIn := in
					uploadedDiff = &copyIn
					mu.Unlock()
					w.WriteHeader(tc.diffStatus)
					if tc.diffStatus == http.StatusOK {
						respond(t, w, protocol.UploadRunDiffResponse{
							RunID:          runID,
							FileCount:      len(in.Files),
							TotalAdditions: in.TotalAdditions,
							TotalDeletions: in.TotalDeletions,
						})
					} else {
						_ = json.NewEncoder(w).Encode(map[string]any{
							"error": map[string]any{"code": "unavailable", "message": "diff endpoint failed"},
						})
					}
				case strings.HasSuffix(r.URL.Path, "/finish"):
					in := readRequest[protocol.FinishRunRequest](t, r)
					mu.Lock()
					callOrder = append(callOrder, "finish")
					mu.Unlock()
					if _, err := localGit(WorkspaceConfig{}).Output(t.Context(), cloneDir, "rev-parse", "--verify", deliveredTaskRef(wsID.String(), issueID.String())); err == nil {
						t.Error("published before FinishRun acknowledgement")
					}
					accepted := in.Outcome
					if tc.refused {
						accepted = "cancelled"
					}
					respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: accepted})
					finishedCh <- in
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()

			var logBuf bytes.Buffer
			cfg := Config{
				APIURL: srv.URL, PAT: testPAT, WorkspaceID: wsID.String(),
				DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
				RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
				Log: &logBuf,
			}
			client, err := newClient(cfg, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}

			d := &daemon{
				cfg:     cfg,
				client:  client,
				runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 2},
				skills:  SkillManager{DataDir: dataDir},
				locks:   &DirLocks{},
				active:  make(map[uuid.UUID]*activeRun),
				adapter: staticSessionAdapter{
					kind: engineKind,
					start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
						if err := os.WriteFile(filepath.Join(opts.WorkDir, "feature.go"), []byte("package widgets\n\nconst Ready = true\n"), 0600); err != nil {
							return nil, err
						}
						return newCompletedSession("sess-diff-1", "implemented feature"), nil
					},
				},
			}

			bundle := &protocol.RunExecutionBundle{
				BranchModel: protocol.BranchModelTask,
				Run: protocol.RunDescriptor{
					ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
					AgentID: agentID, RuntimeID: runtimeID, Generation: 2, RunMode: "json", TriggerKind: "assign",
				},
				RunToken: testRunToken,
				Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-88", Title: "Capture diff"},
				Project: &protocol.ProjectSnapshot{
					ID:   projID,
					Name: "DiffRepo",
					Resources: []protocol.ProjectResourceSnapshot{{
						ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
					}},
				},
				Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
			}

			d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
				t.Errorf("unexpected fatal daemon error: %v", err)
			})

			fin := receive(t, finishedCh)
			want := "completed"
			if tc.wantFailure {
				want = "failed"
			}
			if fin.Outcome != want {
				t.Fatalf("FinishRun outcome = %+v, want %s", fin, want)
			}

			mu.Lock()
			order := slices.Clone(callOrder)
			diff := uploadedDiff
			mu.Unlock()

			if !slices.Equal(order, []string{"diff", "finish"}) {
				t.Fatalf("call order = %v, want [diff finish]", order)
			}
			if diff == nil {
				t.Fatal("expected diff upload request")
			}
			if diff.RuntimeID != runtimeID || diff.Generation != 2 {
				t.Fatalf("diff runtime fence = (%s, %d), want (%s, 2)", diff.RuntimeID, diff.Generation, runtimeID)
			}
			oid, refErr := localGit(WorkspaceConfig{}).Output(t.Context(), cloneDir, "rev-parse", "--verify", deliveredTaskRef(wsID.String(), issueID.String()))
			if tc.refused || tc.wantFailure {
				if refErr == nil {
					t.Fatal("rejected delivery was published")
				}
			} else if refErr != nil || oid != diff.HeadSHA {
				t.Fatalf("delivered reference = %s, %v; uploaded %s", oid, refErr, diff.HeadSHA)
			}
			if diff.BranchName != fin.BranchName || diff.BaseSHA == "" || diff.HeadSHA == "" || diff.BaseSHA == diff.HeadSHA {
				t.Fatalf("diff git metadata = %+v, finish branch=%q", diff, fin.BranchName)
			}
			if len(diff.Files) != 1 || diff.Files[0].Path != "feature.go" || diff.Files[0].Status != "A" || diff.TotalAdditions != 3 {
				t.Fatalf("diff files = %+v (+%d/-%d)", diff.Files, diff.TotalAdditions, diff.TotalDeletions)
			}
			if !strings.Contains(diff.PatchText, "+const Ready = true") {
				t.Fatalf("diff patch missing change:\n%s", diff.PatchText)
			}

			gotLog := logBuf.String()
			if tc.wantFailure && !strings.Contains(gotLog, "upload run diff") {
				t.Fatalf("expected warning in daemon log on HTTP %d, got %q", tc.diffStatus, gotLog)
			}
			if !tc.wantFailure && strings.Contains(gotLog, "upload run diff") {
				t.Fatalf("unexpected diff upload warning on HTTP 200: %q", gotLog)
			}
		})
	}
}

func TestCumulativeDeliveryDiffReadsOnlyCommittedTaskHistory(t *testing.T) {
	t.Parallel()
	repo, base, git := initDiffTestRepo(t)
	ctx := t.Context()
	if _, err := git.Combined(ctx, repo, "switch", "-c", "baton/task"); err != nil {
		t.Fatal(err)
	}
	writeDiffRepoFile(t, repo, "one", "first\n")
	gitCommitAllTest(t, git, repo, "first")
	writeDiffRepoFile(t, repo, "two", "second\n")
	tip := gitCommitAllTest(t, git, repo, "second")
	writeDiffRepoFile(t, repo, "one", "private staged\n")
	if _, err := git.Combined(ctx, repo, "add", "one"); err != nil {
		t.Fatal(err)
	}
	writeDiffRepoFile(t, repo, "two", "private unstaged\n")
	snapshot := func() string {
		refs, err := git.Output(ctx, repo, "show-ref", "--heads")
		if err != nil {
			t.Fatal(err)
		}
		head, err := git.Output(ctx, repo, "symbolic-ref", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		index, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		a, err := os.ReadFile(filepath.Join(repo, "one"))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(repo, "two"))
		if err != nil {
			t.Fatal(err)
		}
		return refs + head + string(index) + string(a) + string(b)
	}
	before := snapshot()
	diff, err := captureDeliveryDiff(ctx, git, repo, "main", "baton/task", nil)
	if err != nil || diff.BaseSHA != base || diff.HeadSHA != tip || len(diff.Files) != 2 || strings.Contains(diff.PatchText, "private") {
		t.Fatalf("diff = %+v, %v", diff, err)
	}
	if before != snapshot() {
		t.Fatal("capture changed the checkout, index or local refs")
	}
}
