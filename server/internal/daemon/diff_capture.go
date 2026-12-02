package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

const diffCaptureTimeout = 30 * time.Second

// diffExcludePathspecs mirrors isExcludedSecretScanPath in ship.go so vendored
// trees and lockfiles never inflate stored diffs or file statistics.
var diffExcludePathspecs = []string{
	".",
	":(exclude,glob)**/vendor/**",
	":(exclude,glob)**/node_modules/**",
	":(exclude,glob)**/pnpm-lock.yaml",
	":(exclude,glob)**/package-lock.json",
	":(exclude,glob)**/yarn.lock",
	":(exclude,glob)**/go.sum",
	":(exclude,glob)**/Cargo.lock",
	":(exclude,glob)**/composer.lock",
	":(exclude,glob)**/Gemfile.lock",
	":(exclude,glob)**/poetry.lock",
	":(exclude,glob)**/uv.lock",
}

type nameStatusEntry struct {
	path   string
	status string
}

type numstatEntry struct {
	path      string
	additions int
	deletions int
	binary    bool
}

func normalizeDiffFileStatus(raw string) string {
	if raw == "" {
		return "M"
	}
	switch raw[0] {
	case 'A', 'C':
		return "A"
	case 'D':
		return "D"
	case 'R':
		return "R"
	default:
		return "M"
	}
}

func parseGitNameStatusZ(raw []byte) []nameStatusEntry {
	if len(raw) == 0 {
		return nil
	}
	parts := bytes.Split(raw, []byte{0})
	var entries []nameStatusEntry
	for i := 0; i < len(parts); {
		statusRaw := string(parts[i])
		i++
		if statusRaw == "" {
			continue
		}
		var filePath string
		if statusRaw[0] == 'R' || statusRaw[0] == 'C' {
			if i+1 >= len(parts) {
				break
			}
			// Rename/copy emits old path followed by new path; track the destination path.
			filePath = string(parts[i+1])
			i += 2
		} else {
			if i >= len(parts) {
				break
			}
			filePath = string(parts[i])
			i++
		}
		if filePath == "" {
			continue
		}
		entries = append(entries, nameStatusEntry{
			path:   filepath.ToSlash(filePath),
			status: normalizeDiffFileStatus(statusRaw),
		})
	}
	return entries
}

func parseGitNumstatZ(raw []byte) []numstatEntry {
	if len(raw) == 0 {
		return nil
	}
	parts := bytes.Split(raw, []byte{0})
	var entries []numstatEntry
	for i := 0; i < len(parts); {
		record := string(parts[i])
		i++
		if record == "" {
			continue
		}
		addStr, rest, ok1 := strings.Cut(record, "\t")
		if !ok1 {
			continue
		}
		delStr, pathPart, ok2 := strings.Cut(rest, "\t")
		if !ok2 {
			continue
		}
		filePath := pathPart
		if filePath == "" {
			// Rename/copy emits an empty path followed by NUL-delimited old and new paths.
			if i+1 >= len(parts) {
				break
			}
			filePath = string(parts[i+1])
			i += 2
		}
		if filePath == "" {
			continue
		}
		entry := numstatEntry{path: filepath.ToSlash(filePath)}
		if addStr == "-" && delStr == "-" {
			entry.binary = true
		} else {
			entry.additions, _ = strconv.Atoi(addStr)
			entry.deletions, _ = strconv.Atoi(delStr)
		}
		entries = append(entries, entry)
	}
	return entries
}

// truncatePatchUTF8 caps patch to at most maxBytes on a valid UTF-8 rune
// boundary, snapping to the last complete line when possible.
func truncatePatchUTF8(patch string, maxBytes int) (string, bool) {
	if len(patch) <= maxBytes {
		return patch, false
	}
	trimmed := truncateUTF8(patch, maxBytes)
	if idx := strings.LastIndexByte(trimmed, '\n'); idx > 0 {
		trimmed = trimmed[:idx+1]
	}
	return trimmed, true
}

func buildDiffArgs(diffSpec string, flags ...string) []string {
	args := make([]string, 0, 1+len(flags)+2+len(diffExcludePathspecs))
	args = append(args, "diff")
	args = append(args, flags...)
	args = append(args, diffSpec, "--")
	args = append(args, diffExcludePathspecs...)
	return args
}

func hasUncommittedTrackedChanges(ctx context.Context, runner gitRunner, repoDir string) bool {
	_, err := runner.Combined(ctx, repoDir, "diff", "--quiet", "HEAD")
	return err != nil && ctx.Err() == nil
}

func resolveDiffTarget(ctx context.Context, runner gitRunner, repoDir, baseCommit, branch string) (baseSHA, headSHA, branchName, diffSpec string, err error) {
	baseSHA, err = runner.Output(ctx, repoDir, "rev-parse", "--verify", "--end-of-options", baseCommit+"^{commit}")
	if err != nil || baseSHA == "" {
		return "", "", "", "", fmt.Errorf("resolve base commit %q: %w", baseCommit, err)
	}

	branchName = strings.TrimPrefix(strings.TrimSpace(branch), "refs/heads/")
	insideWorkTree, _ := runner.Output(ctx, repoDir, "rev-parse", "--is-inside-work-tree")
	hasWorkTree := insideWorkTree == "true"

	if branchName != "" {
		branchSHA, branchErr := runner.Output(ctx, repoDir, "rev-parse", "--verify", "--end-of-options", "refs/heads/"+branchName)
		if branchErr == nil && branchSHA != "" {
			headSHA = branchSHA
			// Only diff against the working tree when repoDir is currently checked out
			// on branchName; finalized local worktrees live in the main repo on another branch.
			if hasWorkTree {
				currentBranch, _ := runner.Output(ctx, repoDir, "symbolic-ref", "--quiet", "--short", "HEAD")
				if currentBranch == branchName && hasUncommittedTrackedChanges(ctx, runner, repoDir) {
					return baseSHA, headSHA, branchName, baseSHA, nil
				}
			}
			return baseSHA, headSHA, branchName, baseSHA + ".." + headSHA, nil
		}
	}

	headSHA, err = runner.Output(ctx, repoDir, "rev-parse", "--verify", "HEAD")
	if err != nil || headSHA == "" {
		return "", "", "", "", fmt.Errorf("resolve HEAD commit: %w", err)
	}
	if branchName == "" {
		branchName, _ = runner.Output(ctx, repoDir, "symbolic-ref", "--quiet", "--short", "HEAD")
	}
	if hasWorkTree && hasUncommittedTrackedChanges(ctx, runner, repoDir) {
		return baseSHA, headSHA, branchName, baseSHA, nil
	}
	return baseSHA, headSHA, branchName, baseSHA + ".." + headSHA, nil
}

// captureWorktreeRunDiff collects changed file statistics and a unified diff
// for a completed run relative to baseCommit. It returns ok=false with nil
// error when no non-excluded files changed.
func captureWorktreeRunDiff(ctx context.Context, runner gitRunner, repoDir, baseCommit, branch string) (protocol.UploadRunDiffRequest, bool, error) {
	return captureWorktreeRunDiffWithRedactor(ctx, runner, repoDir, baseCommit, branch, nil)
}

func captureWorktreeRunDiffWithRedactor(ctx context.Context, runner gitRunner, repoDir, baseCommit, branch string, redact func(string) string) (protocol.UploadRunDiffRequest, bool, error) {
	repoDir = strings.TrimSpace(repoDir)
	baseCommit = strings.TrimSpace(baseCommit)
	if repoDir == "" || baseCommit == "" {
		return protocol.UploadRunDiffRequest{}, false, nil
	}

	baseSHA, headSHA, branchName, diffSpec, err := resolveDiffTarget(ctx, runner, repoDir, baseCommit, branch)
	if err != nil {
		return protocol.UploadRunDiffRequest{}, false, err
	}

	return collectDiff(ctx, runner, repoDir, baseSHA, headSHA, branchName, diffSpec, redact)
}

func captureDeliveryDiff(ctx context.Context, runner gitRunner, repoDir, target, branch string, redact func(string) string) (protocol.UploadRunDiffRequest, error) {
	head, err := runner.Output(ctx, repoDir, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return protocol.UploadRunDiffRequest{}, err
	}
	targetRef := "refs/heads/" + target
	if rawCommitSHAPattern.MatchString(target) {
		targetRef = target
	}
	base, err := runner.Output(ctx, repoDir, "merge-base", targetRef, head)
	if err != nil {
		return protocol.UploadRunDiffRequest{}, err
	}
	diff, _, err := collectDiff(ctx, runner, repoDir, base, head, branch, base+".."+head, redact)
	diff.BaseSHA, diff.HeadSHA, diff.BranchName = base, head, branch
	diff.Cumulative, diff.TargetBranch = true, target
	return diff, err
}

func collectDiff(ctx context.Context, runner gitRunner, repoDir, baseSHA, headSHA, branchName, diffSpec string, redact func(string) string) (protocol.UploadRunDiffRequest, bool, error) {
	nameStatusRaw, err := runner.Raw(ctx, repoDir, buildDiffArgs(diffSpec, "--name-status", "-z", "-M")...)
	if err != nil {
		return protocol.UploadRunDiffRequest{}, false, fmt.Errorf("git diff --name-status: %w", err)
	}
	numstatRaw, err := runner.Raw(ctx, repoDir, buildDiffArgs(diffSpec, "--numstat", "-z", "-M")...)
	if err != nil {
		return protocol.UploadRunDiffRequest{}, false, fmt.Errorf("git diff --numstat: %w", err)
	}

	nameStatuses := parseGitNameStatusZ(nameStatusRaw)
	numstats := parseGitNumstatZ(numstatRaw)
	statsByPath := make(map[string]numstatEntry, len(numstats))
	for _, entry := range numstats {
		statsByPath[entry.path] = entry
	}

	files := make([]protocol.RunDiffFile, 0, len(nameStatuses))
	var totalAdditions, totalDeletions int
	for _, item := range nameStatuses {
		if isExcludedSecretScanPath(item.path) {
			continue
		}
		stat := statsByPath[item.path]
		files = append(files, protocol.RunDiffFile{
			Path:      item.path,
			Status:    item.status,
			Additions: stat.additions,
			Deletions: stat.deletions,
			Binary:    stat.binary,
		})
		totalAdditions += stat.additions
		totalDeletions += stat.deletions
	}
	if len(files) == 0 {
		return protocol.UploadRunDiffRequest{BaseSHA: baseSHA, HeadSHA: headSHA, BranchName: branchName}, false, nil
	}

	rawPatch, err := runner.Raw(ctx, repoDir, buildDiffArgs(diffSpec, "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/", "-M")...)
	if err != nil {
		return protocol.UploadRunDiffRequest{}, false, fmt.Errorf("git diff patch: %w", err)
	}
	patch := strings.ToValidUTF8(strings.ReplaceAll(string(rawPatch), "\x00", ""), "\uFFFD")

	req := protocol.UploadRunDiffRequest{
		BaseSHA:        baseSHA,
		HeadSHA:        headSHA,
		BranchName:     branchName,
		Files:          files,
		TotalAdditions: totalAdditions,
		TotalDeletions: totalDeletions,
	}

	if findings := ScanUploadedDiffForSecrets(patch); len(findings) > 0 || (redact != nil && redact(patch) != patch) {
		req.SecretRedacted = true
		req.PatchText = ""
		return req, true, nil
	}

	req.PatchText, req.Truncated = truncatePatchUTF8(patch, protocol.MaxRunDiffPatchBytes)
	return req, true, nil
}

// UploadRunDiff uploads the captured git diff snapshot for a completed run.
func (c *Client) UploadRunDiff(ctx context.Context, runID uuid.UUID, req protocol.UploadRunDiffRequest) error {
	status, err := c.do(ctx, http.MethodPut, runRoute(runID, "diff"), req, nil, http.StatusOK)
	if err != nil && status == http.StatusNoContent {
		return nil
	}
	return err
}

func (d *daemon) captureAndUploadRunDiff(
	ctx context.Context,
	runID uuid.UUID,
	work *workspace,
	bundle *protocol.RunExecutionBundle,
	out *runExecutionOutcome,
	redact func(string) string,
) {
	if d == nil || d.client == nil || work == nil || out == nil || out.Outcome != "completed" {
		return
	}
	if bundle != nil && bundle.Run.Scope == "chat" {
		return
	}

	if redact == nil {
		redact = func(s string) string { return s }
	}
	fail := func(err error) {
		out.Outcome = "failed"
		out.FailureKind = "transient"
		out.FailureCode = "diff_upload_failed"
		out.FailureMessage = redact(err.Error())
	}

	var repoDir, baseCommit, branch, lockKey string
	if work.localWorktree != nil {
		repoDir = work.localWorktree.gitRoot
		baseCommit = work.localWorktree.baseCommit
		branch = out.BranchName
		lockKey = work.localWorktree.gitRootLockKey
		// When finalize dropped an unchanged worktree branch, BranchName is empty
		// and gitRoot's HEAD belongs to the user rather than the run.
		if branch == "" {
			return
		}
	} else {
		repoDir = work.Name()
		baseCommit = work.initialCommit
		branch = out.BranchName
	}
	if repoDir == "" || baseCommit == "" {
		return
	}

	diffCtx, cancel := context.WithTimeout(ctx, diffCaptureTimeout)
	defer cancel()

	runner := localGit(WorkspaceConfig{AllowFileGitURLs: d.cfg.AllowFileGitURLs})
	var delivery *protocol.UploadRunDiffRequest
	var (
		req     protocol.UploadRunDiffRequest
		hasDiff bool
		capErr  error
	)
	func() {
		if lockKey != "" {
			if locks := d.dirLocks(); locks != nil {
				unlock, err := locks.acquire(diffCtx, lockKey)
				if err != nil {
					capErr = fmt.Errorf("lock repository for diff capture: %w", err)
					return
				}
				defer unlock()
			}
		}
		if work.resource != nil && bundle != nil && bundle.Issue.DeliveryStatus != "" && branch != "" {
			target := ""
			switch {
			case work.localWorktree != nil && work.localWorktree.taskModel:
				target = work.localWorktree.targetBranch
				if work.resource.BaseBranch != "" {
					target = work.resource.BaseBranch
				}
			case work.strategy == "repo_worktree":
				target = work.initialCommit
				if work.resource.BaseBranch != "" {
					target = work.resource.BaseBranch
				}
			}
			if target != "" {
				diff, err := captureDeliveryDiff(diffCtx, runner, repoDir, target, branch, redact)
				if err != nil {
					capErr = fmt.Errorf("capture delivery diff: %w", err)
					return
				} else {
					if work.localWorktree != nil {
						diff.MachineID = work.resource.MachineID
						diff.Directory = work.resource.Path
					}
					delivery = &diff
				}
			}
		}

		req, hasDiff, capErr = captureWorktreeRunDiffWithRedactor(diffCtx, runner, repoDir, baseCommit, branch, redact)
	}()
	if delivery != nil {
		if out.deliveredObject != "" && delivery.HeadSHA != out.deliveredObject {
			fail(errors.New("work branch moved before delivery diff upload"))
			return
		}
		delivery.RuntimeID = d.runtime.ID
		delivery.Generation = d.runtime.Generation
		if err := d.client.UploadRunDiff(diffCtx, runID, *delivery); err != nil {
			fail(fmt.Errorf("upload delivery diff: %w", err))
			return
		}
	}
	if capErr != nil {
		fail(fmt.Errorf("capture run diff for %s failed: %w", runID, capErr))
		return
	}
	if !hasDiff && (out.deliveredObject == "" || branch == "") {
		return
	}

	if out.deliveredObject != "" && req.HeadSHA != out.deliveredObject {
		fail(errors.New("work branch moved before diff upload"))
		return
	}

	req.RuntimeID = d.runtime.ID
	req.Generation = d.runtime.Generation
	if err := d.client.UploadRunDiff(diffCtx, runID, req); err != nil {
		fail(fmt.Errorf("upload run diff for %s failed: %w", runID, err))
	}
}
