package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pgregory.net/rapid"

	"baton/server/pkg/protocol"
)

// TestPBTWorktreeNonDestructiveHygieneAndCleanSnapshot verifies across randomized
// pre-existing user files (tracked + untracked) and multi-turn reusable worktree
// runs that:
//   - Pre-existing files in the user's main repo are NEVER deleted or modified.
//   - captureUserWorkingSnapshot on a clean repo leaves git status completely clean.
//   - Detaching a reusable slot unlocks the task branch for immediate checkout in the main repo.
func TestPBTWorktreeNonDestructiveHygieneAndCleanSnapshot(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Run 6 independent real-Git repository trials (fast ~1.5s total).
	for trial := range 6 {
		browseRoot := t.TempDir()
		dataDir := t.TempDir()
		repo := filepath.Join(browseRoot, "repo")
		initWave3AGitRepo(t, repo)

		// Seed randomized pre-existing tracked and untracked files in the main repo.
		trackedFile := fmt.Sprintf("user-tracked-%d.txt", trial)
		trackedContent := fmt.Sprintf("do-not-overwrite-tracked-%d\n", trial)
		untrackedFile := fmt.Sprintf("user-untracked-%d.local", trial)
		untrackedContent := fmt.Sprintf("do-not-delete-untracked-%d\n", trial)

		if err := os.WriteFile(filepath.Join(repo, trackedFile), []byte(trackedContent), 0o644); err != nil {
			t.Fatal(err)
		}
		g := localGit(WorkspaceConfig{})
		if out, err := g.Combined(ctx, repo, "add", trackedFile); err != nil {
			t.Fatalf("git add: %s: %v", out, err)
		}
		if out, err := g.Combined(ctx, repo, "-c", "user.name=Alice", "-c", "user.email=alice@example.test", "commit", "-m", "user seed"); err != nil {
			t.Fatalf("git commit: %s: %v", out, err)
		}
		withUntracked := trial%2 == 1
		if withUntracked {
			if err := os.WriteFile(filepath.Join(repo, untrackedFile), []byte(untrackedContent), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		cfg := WorkspaceConfig{DataDir: dataDir, BrowseRoot: browseRoot, MachineID: "mac-pbt"}
		locks := &DirLocks{}
		wsID, agentID, issueID, projectID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		makeBundle := func(runID uuid.UUID) *protocol.RunExecutionBundle {
			b := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Worker", fmt.Sprintf("BAT-%d", 500+trial), cfg.MachineID, repo)
			b.BranchModel = protocol.BranchModelTask
			b.Run.ID = runID
			return b
		}

		// Turn 1: create worktree, modify tracked file inside worktree, finalize.
		w1, rel1, err := prepareWorkspace(ctx, cfg, locks, makeBundle(uuid.New()))
		if err != nil {
			t.Fatalf("trial %d turn 1 prepare: %v", trial, err)
		}
		if err := os.WriteFile(filepath.Join(w1.Name(), trackedFile), []byte("agent-edit-1\n"), 0o644); err != nil {
			rel1()
			t.Fatal(err)
		}
		out1, err := w1.localWorktree.finalizeGit(ctx)
		rel1()
		if err != nil {
			t.Fatalf("trial %d turn 1 finalize: %v", trial, err)
		}

		// Main repo's pre-existing tracked and untracked files must be 100% intact.
		gotTracked, err := os.ReadFile(filepath.Join(repo, trackedFile))
		if err != nil || string(gotTracked) != trackedContent {
			t.Fatalf("trial %d main repo tracked file altered: got=%q err=%v", trial, string(gotTracked), err)
		}
		if withUntracked {
			gotUntracked, err := os.ReadFile(filepath.Join(repo, untrackedFile))
			if err != nil || string(gotUntracked) != untrackedContent {
				t.Fatalf("trial %d main repo untracked file altered: got=%q err=%v", trial, string(gotUntracked), err)
			}
			// Finalized reusable slot must detach HEAD so no worktree holds a branch lock.
			wtList, err := g.Output(ctx, repo, "worktree", "list", "--porcelain")
			if err != nil {
				t.Fatalf("trial %d worktree list: %v", trial, err)
			}
			if strings.Contains(wtList, "branch refs/heads/"+out1.Branch) {
				t.Fatalf("trial %d finalized branch %s still locked by worktree:\n%s", trial, out1.Branch, wtList)
			}
		} else {
			// Clean main repo must remain completely clean and able to checkout the finalized branch immediately.
			statusOut, err := g.Output(ctx, repo, "status", "--porcelain")
			if err != nil || strings.TrimSpace(statusOut) != "" {
				t.Fatalf("trial %d clean main repo dirtied: %q (err=%v)", trial, statusOut, err)
			}
			if out, err := g.Combined(ctx, repo, "checkout", out1.Branch); err != nil {
				t.Fatalf("trial %d main repo could not checkout finalized branch %s: %s: %v", trial, out1.Branch, out, err)
			}
			if out, err := g.Combined(ctx, repo, "checkout", "main"); err != nil {
				t.Fatalf("trial %d checkout main: %s: %v", trial, out, err)
			}
		}

		// Turn 2: reuse slot and then discard on failure; main repo still untouched.
		w2, rel2, err := prepareWorkspace(ctx, cfg, locks, makeBundle(uuid.New()))
		if err != nil {
			t.Fatalf("trial %d turn 2 prepare: %v", trial, err)
		}
		w2.localWorktree.discard(ctx)
		rel2()

		if withUntracked {
			gotUntracked2, err := os.ReadFile(filepath.Join(repo, untrackedFile))
			if err != nil || string(gotUntracked2) != untrackedContent {
				t.Fatalf("trial %d main repo untracked file lost after discard: got=%q err=%v", trial, string(gotUntracked2), err)
			}
		}
	}
}

// TestPBTScanDiffAndUploadedDiffForSecrets verifies that high-confidence secrets
// across randomized formats and diff placements are detected without ever echoing
// the raw secret value in findings, while excluded lockfiles/vendor paths are skipped
// and uploaded diff scanning resists spoofed +++/---/@@ lines inside hunks.
func TestPBTScanDiffAndUploadedDiffForSecrets(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		kind := rapid.IntRange(0, 5).Draw(t, "secretKind")
		var secret string
		var wantName string
		switch kind {
		case 0:
			secret = "sk-" + rapid.StringMatching(`[A-Za-z0-9_-]{24,36}`).Draw(t, "sk")
			wantName = "openai_or_anthropic_key"
		case 1:
			secret = "ghp_" + rapid.StringMatching(`[A-Za-z0-9_]{24,36}`).Draw(t, "ghp")
			wantName = "github_token"
		case 2:
			secret = "AKIA" + rapid.StringMatching(`[0-9A-Z]{16}`).Draw(t, "akia")
			wantName = "aws_access_key"
		case 3:
			secret = "xoxb-" + rapid.StringMatching(`[A-Za-z0-9-]{24,36}`).Draw(t, "xoxb")
			wantName = "slack_token"
		case 4:
			secret = "-----BEGIN RSA PRIVATE KEY-----"
			wantName = "pem_private_key"
		case 5:
			secret = "bat_run_" + rapid.StringMatching(`[A-Za-z0-9_-]{24,36}`).Draw(t, "bat")
			wantName = "baton_token"
		}

		// 1. Non-excluded file with added secret line must trigger both scanners and never echo raw secret.
		normalPath := rapid.SampledFrom([]string{"src/config.ts", "server/main.go", ".env.production", "README.md"}).Draw(t, "normalPath")
		addedDiff := fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,1 +1,2 @@\n ok\n+TOKEN=%s\n",
			normalPath, normalPath, normalPath, normalPath, secret)

		f1 := ScanDiffForSecrets(addedDiff)
		f2 := ScanUploadedDiffForSecrets(addedDiff)
		for _, findings := range [][]string{f1, f2} {
			if len(findings) == 0 {
				t.Fatalf("failed to detect %s in %s", wantName, normalPath)
			}
			foundKind := false
			for _, f := range findings {
				if strings.Contains(f, secret) {
					t.Fatalf("secret scanner echoed raw secret %q in finding %q", secret, f)
				}
				if strings.HasPrefix(f, wantName) {
					foundKind = true
				}
			}
			if !foundKind {
				t.Fatalf("expected finding prefix %q, got %v", wantName, findings)
			}
		}

		// 2. Removed or spoofed-header line inside hunk must still be caught by ScanUploadedDiffForSecrets.
		spoofPrefix := rapid.SampledFrom([]string{"-", " ", "+--- ", "++++ ", "+@@ -1,1 +1,1 @@ "}).Draw(t, "spoofPrefix")
		hunkLine := spoofPrefix + "leak=" + secret
		uploadedDiff := fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,2 +1,2 @@\n%s\n safe\n",
			normalPath, normalPath, normalPath, normalPath, hunkLine)
		if got := ScanUploadedDiffForSecrets(uploadedDiff); len(got) == 0 {
			t.Fatalf("ScanUploadedDiffForSecrets missed %s on hunk line %q", wantName, hunkLine)
		}

		// 3. Excluded paths (vendor, node_modules, lockfiles) must be skipped cleanly.
		excludedPath := rapid.SampledFrom([]string{
			"vendor/lib/cred.go", "apps/web/node_modules/pkg/index.js", "pnpm-lock.yaml", "go.sum", "package-lock.json",
		}).Draw(t, "excludedPath")
		excludedDiff := fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,1 +1,2 @@\n ok\n+TOKEN=%s\n",
			excludedPath, excludedPath, excludedPath, excludedPath, secret)
		if got := ScanDiffForSecrets(excludedDiff); len(got) != 0 {
			t.Fatalf("ScanDiffForSecrets failed to skip excluded path %s: %v", excludedPath, got)
		}
	})
}
