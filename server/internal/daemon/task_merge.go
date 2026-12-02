package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

type taskSource struct {
	issue                     protocol.RelatedIssue
	kind, branch, tip, status string
}

// The receiver holds its own task lock, but no repository lock, while
// snapshotting each source. A skipped source is retried on a later run.
func snapshotTaskSources(ctx context.Context, cfg WorkspaceConfig, locks *DirLocks, root, commonKey string, b *protocol.RunExecutionBundle) ([]taskSource, error) {
	r := b.TaskRelationships
	if r == nil {
		return nil, nil
	}
	var sources []taskSource
	seen := map[uuid.UUID]bool{b.Run.IssueID: true}
	appendIssues := func(kind string, issues []protocol.RelatedIssue) {
		for _, i := range issues {
			if !seen[i.ID] {
				sources = append(sources, taskSource{issue: i, kind: kind})
				seen[i.ID] = true
			}
		}
	}
	if !r.SquadAssigned || r.Responsible {
		appendIssues("sub-issue", r.FinishedChildren)
	}
	appendIssues("prerequisite", r.FinishedPrerequisites)
	timeout := cfg.sourceWaitTimeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	outstanding := make(map[uuid.UUID]bool)
	for _, child := range b.JoinedChildren {
		outstanding[child.ID] = len(child.OutstandingRuns) > 0
	}
	for i := range sources {
		s := &sources[i]
		if outstanding[s.issue.ID] {
			s.status = "still finishing"
			continue
		}
		key := taskLockKey(commonKey, s.issue.ID.String())
		var release func()
		if (b.Issue.ParentID != nil && *b.Issue.ParentID == s.issue.ID) || (r.Parent != nil && r.Parent.ID == s.issue.ID) {
			release, _ = locks.tryAcquireKeys([]string{key})
		} else {
			wait, cancel := context.WithTimeout(ctx, timeout)
			var err error
			release, err = locks.acquireSource(wait, taskLockKey(commonKey, b.Run.IssueID.String()), key)
			cancel()
			if err != nil && !errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			if release != nil {
				release()
			}
			return nil, err
		}
		if release == nil {
			s.status = "still finishing"
			continue
		}
		err := s.resolveDelivery(ctx, cfg, root, b.Run.WorkspaceID.String())
		if err != nil {
			release()
			return nil, err
		}
		release()
	}
	return sources, nil
}

const uncertainDelivery = "delivered before the upgrade, result cannot be identified, rerun the sub-task"

func (s *taskSource) resolveDelivery(ctx context.Context, cfg WorkspaceConfig, root, ws string) error {
	g := localGit(cfg)
	ref := deliveredTaskRef(ws, s.issue.ID.String())
	legacy := "refs/baton/empty-tasks/" + ws + "/" + s.issue.ID.String()
	oid, _ := g.Output(ctx, root, "rev-parse", "--verify", "--quiet", ref)
	s.status = "missing on this machine"
	empty, err := emptyDelivery(ctx, g, root)
	if err != nil {
		return err
	}
	target := oid
	switch {
	case oid != "" && (s.issue.DeliveryRunID == uuid.Nil || localDeliveryCurrent(ctx, g, root, ref, s.issue)):
		// The local publication may postdate this parent claim.
	case s.issue.HeadSHA != "":
		if (len(s.issue.HeadSHA) != 40 && len(s.issue.HeadSHA) != 64) || strings.Trim(s.issue.HeadSHA, "0123456789abcdefABCDEF") != "" {
			return nil
		}
		target, _ = g.Output(ctx, root, "rev-parse", "--verify", "--quiet", s.issue.HeadSHA+"^{commit}")
		if target == "" {
			return nil
		}
	case s.issue.DeliveryRunID != uuid.Nil && s.issue.DeliveredBranch == "" && (s.issue.EmptyDelivery || hasLegacyEmptyDelivery(ctx, g, root, legacy)):
		// An accepted empty task result can be restored even after a failed checkpoint.
		target = empty
	case s.issue.DeliveryRunID != uuid.Nil && s.issue.Uncertain:
		s.status = uncertainDelivery
		return nil
	case s.issue.DeliveryRunID != uuid.Nil:
		s.branch, target = ownedTaskTip(ctx, cfg, root, ws, s.issue)
		if target == "" || (s.issue.DeliveredBranch != "" && s.branch != s.issue.DeliveredBranch) {
			return nil
		}
	}
	if target == "" {
		return nil
	}
	if target != oid {
		target, err = publishTaskDelivery(ctx, g, root, ref, target, s.issue.DeliveredAt, s.issue.DeliveryRunID)
		if err != nil {
			return err
		}
	}
	if target == empty {
		s.status = "no changes"
	} else {
		s.tip = target
		s.status = ""
	}
	return nil
}

func hasLegacyEmptyDelivery(ctx context.Context, g gitRunner, root, ref string) bool {
	size, err := g.Output(ctx, root, "cat-file", "-s", ref)
	return err == nil && size == "0"
}

func localDeliveryCurrent(ctx context.Context, g gitRunner, root, ref string, issue protocol.RelatedIssue) bool {
	last, err := g.Output(ctx, root, "reflog", "show", "-1", "--format=%gs", ref)
	return err == nil && last >= deliveryStamp(issue.DeliveredAt, issue.DeliveryRunID)
}

func (w *localWorktreeSession) deliveryBase() string {
	if w.agentStart != "" {
		return w.agentStart
	}
	return w.baseCommit
}

func (w *localWorktreeSession) mergeTaskSources(ctx context.Context) error {
	stopped := len(w.replayConflicts) > 0
	g := localGit(w.cfg)
	for i := range w.sources {
		s := &w.sources[i]
		if s.tip == "" {
			continue
		}
		_, err := g.Combined(ctx, w.worktreePath, "merge-base", "--is-ancestor", s.tip, "HEAD")
		if err == nil {
			s.status = "already included"
			continue
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return err
		}
		if stopped {
			s.status = "pending"
			continue
		}
		args := append(gitCommitIdentityArgs(ctx, w.cfg, w.worktreePath), "-c", "rerere.enabled=false", "merge", "--no-ff", "--commit", "--no-squash", "--no-edit", "--no-gpg-sign", "-m", "Merge "+s.kind+" "+s.issue.Identifier, s.tip)
		if out, err := g.Combined(ctx, w.worktreePath, args...); err != nil {
			paths, listErr := listUnmergedPaths(ctx, w.cfg, w.worktreePath)
			if listErr != nil || len(paths) == 0 {
				return fmt.Errorf("merge %s: %s: %w", s.issue.Identifier, redactGitDiagnostic(out), err)
			}
			w.mergeConflicts = paths
			s.status = "conflict"
			stopped = true
		} else {
			s.status = "merged"
			w.agentStart, err = g.Output(ctx, w.worktreePath, "rev-parse", "HEAD")
			if err != nil {
				return err
			}
		}
	}
	if w.integration {
		for _, path := range append(slices.Clone(w.replayConflicts), w.mergeConflicts...) {
			state, err := w.inspectConflict(ctx, path)
			if err != nil {
				return err
			}
			if !state.markers {
				if w.markerless == nil {
					w.markerless = make(map[string]conflictFile)
				}
				w.markerless[path] = state
			}
		}
	}
	return nil
}

func (w *localWorktreeSession) outstandingSources(ctx context.Context) []string {
	var ids []string
	for _, s := range w.sources {
		if s.status == "no changes" {
			continue
		}
		if s.tip != "" {
			if _, err := localGit(w.cfg).Combined(ctx, w.gitRoot, "merge-base", "--is-ancestor", s.tip, "refs/heads/"+w.branch); err == nil {
				continue
			}
		}
		ids = append(ids, s.issue.Identifier)
	}
	return ids
}

type conflictFile struct {
	mode    os.FileMode
	digest  [sha256.Size]byte
	markers bool
}

func (w *localWorktreeSession) inspectConflict(ctx context.Context, path string) (conflictFile, error) {
	root, err := os.OpenRoot(w.worktreePath)
	if err != nil {
		return conflictFile{}, err
	}
	defer root.Close()
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return conflictFile{}, nil
	}
	if err != nil {
		return conflictFile{}, err
	}
	state := conflictFile{mode: info.Mode()}
	if info.Mode()&os.ModeSymlink != 0 {
		dest, err := root.Readlink(path)
		state.digest = sha256.Sum256([]byte(dest))
		return state, err
	}
	if !info.Mode().IsRegular() {
		return state, nil
	}
	data, err := root.ReadFile(path)
	if err != nil {
		return state, err
	}
	state.digest = sha256.Sum256(data)
	attr, err := localGit(w.cfg).Raw(ctx, w.worktreePath, "check-attr", "-z", "conflict-marker-size", "--", path)
	if err != nil {
		return state, err
	}
	parts := bytes.Split(attr, []byte{0})
	size := 7
	if len(parts) >= 3 {
		if n, err := strconv.Atoi(string(parts[2])); err == nil && n > 0 {
			size = n
		}
	}
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if len(line) < size || !strings.ContainsRune("<|=>", rune(line[0])) {
			continue
		}
		count := 0
		for count < len(line) && line[count] == line[0] {
			count++
		}
		if count == size && (count == len(line) || line[count] == ' ' || line[count] == '\r') {
			state.markers = true
			break
		}
	}
	return state, nil
}

func (w *localWorktreeSession) finishTaskMerge(ctx context.Context) error {
	paths := append(slices.Clone(w.replayConflicts), w.mergeConflicts...)
	g := localGit(w.cfg)
	mergeHead, err := g.Output(ctx, w.worktreePath, "rev-parse", "-q", "--verify", "MERGE_HEAD")
	active := err == nil
	allowed := slices.ContainsFunc(w.sources, func(s taskSource) bool {
		return s.tip == mergeHead && (s.status == "conflict" || s.status == "pending")
	})
	if !active && len(paths) == 0 {
		return nil
	}
	if active && !allowed {
		return fmt.Errorf("unexpected merge head %s", mergeHead)
	}
	if !isHeadAttachedToBranch(ctx, w.cfg, w.worktreePath, w.branch) {
		return errors.New("task branch is no longer checked out")
	}
	unmerged, err := listUnmergedPaths(ctx, w.cfg, w.worktreePath)
	if err != nil {
		return err
	}
	for _, p := range unmerged {
		if !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	for _, p := range paths {
		state, err := w.inspectConflict(ctx, p)
		if err != nil {
			return err
		}
		if state.markers {
			return fmt.Errorf("conflict markers remain in %q", p)
		}
		needsStage := slices.Contains(unmerged, p)
		if !needsStage && active {
			// A file may have been staged before its conflict markers were removed.
			_, diffErr := g.Combined(ctx, w.worktreePath, "--literal-pathspecs", "diff", "--quiet", "--", p)
			needsStage = diffErr != nil
		}
		if needsStage {
			if prev, ok := w.markerless[p]; ok && prev == state && slices.Contains(unmerged, p) {
				return fmt.Errorf("unchanged unresolved conflict in %q", p)
			}
			if _, err := g.Combined(ctx, w.worktreePath, "--literal-pathspecs", "add", "-A", "--", p); err != nil {
				return err
			}
		}
	}
	if active {
		before, err := g.Output(ctx, w.worktreePath, "rev-parse", "HEAD")
		if err != nil {
			return err
		}
		args := append(gitCommitIdentityArgs(ctx, w.cfg, w.worktreePath), "commit", "--no-edit", "--no-gpg-sign")
		if _, err := g.Combined(ctx, w.worktreePath, args...); err != nil {
			return err
		}
		if before == w.deliveryBase() {
			w.agentStart, err = g.Output(ctx, w.worktreePath, "rev-parse", "HEAD")
			return err
		}
	}
	return nil
}
