package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"baton/server/pkg/protocol"
)

const (
	localWorktreeDirName          = "wt"
	localWorktreeSnapshotIndex    = ".baton-snapshot-index"
	localWorktreeReusableMarker   = ".baton-reusable"
	localWorktreeRunIDMarker      = ".baton-run-id"
	localWorktreeMaxUntrackedNum  = 2000
	localWorktreeMaxUntrackedByte = 200 << 20 // 200 MiB
	localWorktreeGitTimeout       = 2 * time.Minute
	localWorktreeMaxFallbackTry   = 16
	localWorktreeMaxLeftoverList  = 200
	localWorktreeRepairCommitMsg  = "chore(baton): restore run changes onto task branch"

	localStateRefPrefix = "refs/baton/local-state/"
	leftoverRefPrefix   = "refs/baton/leftovers/"

	ownerTrailerWorkspace = "Baton-Workspace"
	ownerTrailerAgent     = "Baton-Agent"
	ownerTrailerIssue     = "Baton-Issue"
)

type worktreeOwner struct {
	taskModel   bool
	WorkspaceID string
	AgentID     string
	IssueID     string
}

func (o worktreeOwner) valid() bool {
	return o.WorkspaceID != "" && ((o.AgentID == "") == o.taskModel) && o.IssueID != ""
}

func deliveredTaskRef(workspaceID, issueID string) string {
	return "refs/baton/delivered/" + workspaceID + "/" + issueID
}

func (o worktreeOwner) fingerprint() string {
	sum := sha256.Sum256([]byte(o.WorkspaceID + "\x00" + o.AgentID + "\x00" + o.IssueID))
	return hex.EncodeToString(sum[:])[:12]
}

type localBranchRecord struct {
	targetBranch  string
	parentStarted bool
	state         string
	checkpoint    string
	owner         worktreeOwner
}

type localBranchPlan struct {
	targetBranch   string
	parentStarted  bool
	taskModel      bool
	name           string
	base           string
	conversational bool
	continues      bool
	reset          bool
	tracksState    bool
	priorState     string
	owner          worktreeOwner
}

func (p localBranchPlan) altName(runID string) string {
	key := shortUUIDSegment(runID)
	if p.conversational {
		return p.name + "-" + key
	}
	return fmt.Sprintf("%s-%d", p.name, time.Now().Unix())
}

// localWorktreeSession manages a single isolated git worktree created for a
// local_directory project resource configured with mode="worktree".
type localWorktreeSession struct {
	targetBranch      string
	integration       bool
	container         bool
	reusable          bool
	sources           []taskSource
	markerless        map[string]conflictFile
	mergeConflicts    []string
	agentStart        string
	parentStarted     bool
	readOnly          bool
	releaseTaskLock   func()
	taskModel         bool
	cfg               WorkspaceConfig
	locks             *DirLocks
	gitRoot           string
	gitRootLockKey    string
	runEnvDir         string
	worktreePath      string
	workDir           string
	branch            string
	baseCommit        string
	createdBranch     bool
	continued         bool
	dirtyBaseCaptured bool
	replayConflicts   []string
	userState         string
	priorState        string
	owner             worktreeOwner
	tracksState       bool
	snapshotPending   bool
	addCoAuthoredBy   bool
	runID             string
	aborted           error
}

type localWorktreeOutcome struct {
	deliveredObject string
	UnmergedSources []string
	Branch          string
	AutoCommitted   bool
	LeftoverRef     string
	PreservedPath   string
	FailureCode     string
}

type deliveryRepairPlan struct {
	Branch        string
	BaseCommit    string
	Tip           string
	Reason        string
	CommittedOnly bool
	LeftoverTree  string
}

func (p *deliveryRepairPlan) Steps() [][]string {
	if p.CommittedOnly {
		return [][]string{
			{"read-tree", p.Tip},
			{"symbolic-ref", "HEAD", "refs/heads/" + p.Branch},
			{"reset", "--soft", p.BaseCommit},
			{"commit", "--allow-empty", "-m", localWorktreeRepairCommitMsg},
			{"read-tree", p.LeftoverTree},
		}
	}
	return [][]string{
		{"add", "-A"},
		{"symbolic-ref", "HEAD", "refs/heads/" + p.Branch},
		{"reset", "--soft", p.BaseCommit},
		{"commit", "-m", localWorktreeRepairCommitMsg},
	}
}

func (w *localWorktreeSession) commitsAllLeftovers() bool {
	return w != nil && w.snapshotPending
}

func prepareLocalWorktreeSession(
	ctx context.Context,
	cfg WorkspaceConfig,
	locks *DirLocks,
	work *workspace,
	bundle *protocol.RunExecutionBundle,
	container bool,
) (*localWorktreeSession, error) {
	source := filepath.Clean(work.Name())
	runGitSource := func(args ...string) (string, error) {
		if err := work.verify(); err != nil {
			return "", err
		}
		return localGit(cfg).Output(ctx, source, args...)
	}
	top, err := runGitSource("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, gitPreparationError(err, "worktree_not_git_repo", "local directory is not inside a git repository")
	}
	gitRoot, err := filepath.EvalSymlinks(top)
	if err != nil {
		return nil, &PreparationError{"worktree_not_git_repo", "could not resolve git repository root"}
	}
	gitRoot = filepath.Clean(gitRoot)

	// Enforce BrowseRoot containment on the resolved git root so a subdirectory
	// inside BrowseRoot cannot act on a parent repository outside BrowseRoot.
	browseBase, err := filepath.EvalSymlinks(cfg.BrowseRoot)
	if err != nil {
		return nil, &PreparationError{"invalid_path", "browse root is unavailable"}
	}
	if _, ok := within(browseBase, gitRoot); !ok {
		return nil, &PreparationError{"invalid_path", "git repository root is outside the browse root"}
	}
	for _, subdir := range []string{"worktrees", "repos", "scratch", "run-skills", "run-plugins", "chats"} {
		managed, err := canonicalPath(filepath.Join(cfg.DataDir, subdir))
		if err != nil {
			return nil, err
		}
		if insideManagedDirectory(managed, gitRoot) {
			return nil, &PreparationError{"invalid_path", "git repository root is inside daemon-managed storage"}
		}
	}

	relSubdir, err := relativeDirInsideRoot(gitRoot, source)
	if err != nil {
		return nil, &PreparationError{"invalid_path", "local directory is not inside its git repository root"}
	}

	projectSegment := "project"
	if bundle != nil && bundle.Project != nil {
		projectSegment = bundle.Project.ID.String()
	}
	runSegment := "run"
	if bundle != nil && bundle.Run.ID.String() != "00000000-0000-0000-0000-000000000000" {
		runSegment = bundle.Run.ID.String()
	} else if bundle != nil && bundle.Run.IssueID.String() != "00000000-0000-0000-0000-000000000000" {
		runSegment = bundle.Run.IssueID.String()
	}
	taskModel := bundle != nil && bundle.BranchModel == protocol.BranchModelTask
	readOnly := taskModel && bundle.Run.TriggerKind == "squad_parallel"
	reusableSlot := taskModel && !container && !readOnly && bundle.Run.IssueID != uuid.Nil
	slotSegment := runSegment
	if reusableSlot {
		slotSegment = "slot-" + bundle.Run.IssueID.String()
	}
	runEnvDir, err := canonicalPath(filepath.Join(cfg.DataDir, "worktrees", projectSegment, slotSegment))
	if err != nil {
		return nil, err
	}
	worktreePath := filepath.Join(runEnvDir, localWorktreeDirName)
	if worktreePath == gitRoot || worktreePath == source {
		return nil, &PreparationError{"invalid_path", "local checkout overlaps its managed worktree"}
	}

	gitRootLockKey, err := directoryKey(gitRoot)
	if err != nil {
		return nil, err
	}
	var sources []taskSource
	var releaseTaskLock func()
	if taskModel {
		commonDir, err := runGitSource("rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return nil, err
		}
		commonKey, err := directoryKey(commonDir)
		if err != nil {
			return nil, err
		}
		if !readOnly {
			releaseTaskLock, err = locks.acquire(ctx, taskLockKey(commonKey, bundle.Run.IssueID.String()))
			if err != nil {
				return nil, err
			}
			defer func() {
				if releaseTaskLock != nil {
					releaseTaskLock()
				}
			}()
			sources, err = snapshotTaskSources(ctx, cfg, locks, gitRoot, commonKey, bundle)
			if err != nil {
				return nil, err
			}
		}
	}
	unlockRepo, err := locks.acquire(ctx, gitRootLockKey)
	if err != nil {
		return nil, err
	}
	defer unlockRepo()

	if err := work.verify(); err != nil {
		return nil, err
	}
	reuseExisting := false
	if _, statErr := os.Stat(worktreePath); statErr == nil {
		if reusableSlot {
			if isReusableWorktreeSlot(runEnvDir) {
				reuseExisting = true
				_ = os.Remove(filepath.Join(runEnvDir, localWorktreeReusableMarker))
			} else {
				// Preserve any unfinalized failed worktree left on disk from an earlier run.
				if prevRun, _ := os.ReadFile(filepath.Join(runEnvDir, localWorktreeRunIDMarker)); strings.TrimSpace(string(prevRun)) == runSegment {
					return nil, &PreparationError{"worktree_replay_failed", "earlier worktree for this run is preserved on disk"}
				}
				reusableSlot = false
				runEnvDir, err = canonicalPath(filepath.Join(cfg.DataDir, "worktrees", projectSegment, runSegment))
				if err != nil {
					return nil, err
				}
				worktreePath = filepath.Join(runEnvDir, localWorktreeDirName)
				if _, runStatErr := os.Stat(worktreePath); runStatErr == nil {
					return nil, &PreparationError{"worktree_replay_failed", "earlier worktree for this run is preserved on disk"}
				}
			}
		} else if taskModel {
			return nil, &PreparationError{"worktree_replay_failed", "earlier worktree for this run is preserved on disk"}
		} else {
			_ = removeLocalWorktreeDir(ctx, cfg, gitRoot, worktreePath)
		}
	}
	if !reuseExisting {
		_ = os.RemoveAll(runEnvDir)
		if err := os.MkdirAll(runEnvDir, 0700); err != nil {
			return nil, err
		}
	}
	_ = os.WriteFile(filepath.Join(runEnvDir, localWorktreeRunIDMarker), []byte(runSegment+"\n"), 0600)
	cleanupEnvOnErr := true
	defer func() {
		if cleanupEnvOnErr {
			if reuseExisting {
				_ = removeLocalWorktreeDir(ctx, cfg, gitRoot, worktreePath)
			}
			_ = os.RemoveAll(runEnvDir)
		}
	}()

	_, _ = localGit(cfg).Combined(ctx, gitRoot, "worktree", "prune")
	pruneOrphanedLocalRefs(ctx, cfg, gitRoot)

	headSHA, err := localGit(cfg).Output(ctx, gitRoot, "rev-parse", "--verify", "HEAD")
	if err != nil || headSHA == "" {
		return nil, &PreparationError{"worktree_no_commits", "git repository has no commits; create an initial commit or switch to in_place mode"}
	}

	workDir := filepath.Join(worktreePath, relSubdir)
	plan := resolveLocalBranchPlan(ctx, cfg, gitRoot, bundle, headSHA)
	if readOnly {
		branch := ""
		start := headSHA
		if plan.continues || plan.reset {
			branch = plan.name
			start, err = localGit(cfg).Output(ctx, gitRoot, "rev-parse", "--verify", "refs/heads/"+branch)
			if err != nil {
				return nil, err
			}
		}
		if _, err := localGit(cfg).Combined(ctx, gitRoot, "worktree", "add", "--detach", "--", worktreePath, start); err != nil {
			return nil, err
		}
		if _, err := os.Stat(workDir); err != nil {
			_ = removeLocalWorktreeDir(ctx, cfg, gitRoot, worktreePath)
			return nil, &PreparationError{"invalid_path", "configured subdirectory does not exist in prepared worktree"}
		}
		cleanupEnvOnErr = false
		return &localWorktreeSession{cfg: cfg, locks: locks, gitRoot: gitRoot, gitRootLockKey: gitRootLockKey, runEnvDir: runEnvDir, worktreePath: worktreePath, workDir: workDir, branch: branch, baseCommit: start, taskModel: true, readOnly: true, runID: runSegment}, nil
	}

	if taskModel && plan.tracksState && !plan.continues && !plan.reset && bundle.TaskRelationships != nil && bundle.TaskRelationships.Parent != nil {
		_, tip := ownedTaskTip(ctx, cfg, gitRoot, plan.owner.WorkspaceID, *bundle.TaskRelationships.Parent)
		if tip != "" {
			plan.base = tip
			plan.parentStarted = true
		}
	}
	integration := taskModel && bundle.TaskRelationships != nil
	parentStarted := plan.parentStarted
	plan.parentStarted = integration && parentStarted
	if !plan.continues || plan.reset {
		plan.targetBranch, _ = localGit(cfg).Output(ctx, gitRoot, "symbolic-ref", "--short", "--quiet", "HEAD")
	}
	var userState string
	if plan.parentStarted {
		// Phase 1 readers expect a snapshot with HEAD as its first parent.
		args := append(gitCommitIdentityArgs(ctx, cfg, gitRoot), "commit-tree", headSHA+"^{tree}", "-p", headSHA, "-m", "baton: inherited local baseline")
		userState, err = localGit(cfg).Output(ctx, gitRoot, args...)
		if err != nil {
			return nil, fmt.Errorf("record inherited baseline: %w", err)
		}
	} else {
		if err := checkUntrackedReplayLimits(ctx, cfg, gitRoot); err != nil {
			return nil, err
		}

		userState, err = captureUserWorkingSnapshot(ctx, cfg, gitRoot, runEnvDir, headSHA)
		if err != nil {
			return nil, &PreparationError{"worktree_replay_failed", fmt.Sprintf("could not capture uncommitted changes: %v", err)}
		}

	}
	var actualBranch string
	var createdBranch bool
	if reuseExisting {
		reusedBranch, reusedCreated, reusedOK, reuseErr := reuseLocalWorktreeForPlan(ctx, cfg, gitRoot, worktreePath, plan)
		if reuseErr != nil {
			return nil, reuseErr
		}
		if reusedOK {
			actualBranch, createdBranch = reusedBranch, reusedCreated
		} else {
			reuseExisting = false
			_ = removeLocalWorktreeDir(ctx, cfg, gitRoot, worktreePath)
			_ = os.RemoveAll(runEnvDir)
			if mkErr := os.MkdirAll(runEnvDir, 0700); mkErr != nil {
				return nil, mkErr
			}
			_ = os.WriteFile(filepath.Join(runEnvDir, localWorktreeRunIDMarker), []byte(runSegment+"\n"), 0600)
			actualBranch, createdBranch, err = addLocalWorktreeForPlan(ctx, cfg, gitRoot, worktreePath, plan, runSegment)
		}
	} else {
		actualBranch, createdBranch, err = addLocalWorktreeForPlan(ctx, cfg, gitRoot, worktreePath, plan, runSegment)
	}
	if err != nil {
		var prep *PreparationError
		if errors.As(err, &prep) {
			return nil, prep
		}
		return nil, &PreparationError{"worktree_replay_failed", err.Error()}
	}

	wt := &localWorktreeSession{
		taskModel:     plan.taskModel,
		reusable:      reusableSlot,
		parentStarted: parentStarted, targetBranch: plan.targetBranch,
		cfg:             cfg,
		locks:           locks,
		gitRoot:         gitRoot,
		gitRootLockKey:  gitRootLockKey,
		runEnvDir:       runEnvDir,
		worktreePath:    worktreePath,
		workDir:         workDir,
		branch:          actualBranch,
		baseCommit:      plan.base,
		createdBranch:   createdBranch,
		continued:       plan.continues,
		userState:       userState,
		priorState:      plan.priorState,
		owner:           plan.owner,
		tracksState:     plan.tracksState && actualBranch == plan.name,
		addCoAuthoredBy: bundle != nil && bundle.AddCoAuthoredBy,
		runID:           runSegment,
	}

	rollback := func() {
		_ = removeLocalWorktreeDir(ctx, cfg, gitRoot, worktreePath)
		if createdBranch {
			dropBranchAndRefs(ctx, cfg, gitRoot, actualBranch)
		}
	}

	conflicts, replayErr := replayUserWorkingSnapshot(ctx, cfg, worktreePath, plan, userState)
	if replayErr != nil {
		rollback()
		return nil, &PreparationError{"worktree_replay_failed", replayErr.Error()}
	}
	wt.replayConflicts = conflicts
	wt.snapshotPending = len(conflicts) > 0

	if _, diffErr := localGit(cfg).Combined(ctx, gitRoot, "diff", "--quiet", headSHA, userState); diffErr != nil {
		wt.dirtyBaseCaptured = true
	}

	if len(conflicts) == 0 {
		dirty, dirtyErr := isWorktreeDirty(ctx, cfg, worktreePath)
		if dirtyErr != nil {
			rollback()
			return nil, &PreparationError{"worktree_replay_failed", fmt.Sprintf("inspect prepared worktree: %v", dirtyErr)}
		}
		if dirty {
			baseline, baseErr := commitWorktreeBaseline(ctx, cfg, worktreePath, plan.continues)
			if baseErr != nil {
				rollback()
				return nil, &PreparationError{"worktree_replay_failed", fmt.Sprintf("commit baseline state: %v", baseErr)}
			}
			wt.baseCommit = baseline
		}
		if err := wt.recordState(ctx, wt.baseCommit); err != nil && integration {
			rollback()
			return nil, &PreparationError{"worktree_replay_failed", err.Error()}
		}
	}

	if _, err := os.Stat(wt.workDir); err != nil {
		rollback()
		return nil, &PreparationError{"invalid_path", "configured subdirectory does not exist in prepared worktree"}
	}

	wt.integration = integration
	wt.sources = sources
	if err := wt.mergeTaskSources(ctx); err != nil {
		cleanupEnvOnErr = false
		return nil, &PreparationError{"worktree_replay_failed", fmt.Sprintf("integrate task sources: %v (worktree preserved at %s)", err, wt.worktreePath)}
	}
	wt.releaseTaskLock = releaseTaskLock
	releaseTaskLock = nil
	cleanupEnvOnErr = false
	return wt, nil
}

func (w *localWorktreeSession) discard(ctx context.Context) {
	if w == nil {
		return
	}
	unlock, err := w.locks.acquire(ctx, w.gitRootLockKey)
	if err != nil {
		return
	}
	defer unlock()
	_ = removeLocalWorktreeDir(ctx, w.cfg, w.gitRoot, w.worktreePath)
	if w.createdBranch && len(w.sources) == 0 {
		dropBranchAndRefs(ctx, w.cfg, w.gitRoot, w.branch)
	}
	_ = os.RemoveAll(w.runEnvDir)
}

func (w *localWorktreeSession) finalizeGit(ctx context.Context) (localWorktreeOutcome, error) {
	if w == nil {
		return localWorktreeOutcome{}, nil
	}
	outcome := localWorktreeOutcome{Branch: w.branch}
	unlock, err := w.locks.acquire(ctx, w.gitRootLockKey)
	if err != nil {
		outcome.Branch = ""
		outcome.PreservedPath = w.worktreePath
		outcome.FailureCode = "worktree_delivery_refused"
		return outcome, fmt.Errorf("lock repository %q to finalize branch %s: %w (worktree preserved at %s)", w.gitRoot, w.branch, err, w.worktreePath)
	}
	defer unlock()
	if w.readOnly {
		return w.finalizeReview(ctx, outcome)
	}

	if w.aborted != nil {
		outcome.Branch = ""
		outcome.PreservedPath = w.worktreePath
		outcome.FailureCode = "worktree_delivery_refused"
		return outcome, fmt.Errorf("refusing to deliver branch %s: %w (worktree preserved at %s)", w.branch, w.aborted, w.worktreePath)
	}

	if w.integration {
		err := w.finishTaskMerge(ctx)
		outcome.UnmergedSources = w.outstandingSources(ctx)
		if err != nil {
			outcome.Branch = ""
			outcome.PreservedPath = w.worktreePath
			outcome.FailureCode = "worktree_unresolved_conflict"
			return outcome, fmt.Errorf("finish merge: %w (worktree preserved at %s)", err, w.worktreePath)
		}
	}
	unmerged, unmergedErr := listUnmergedPaths(ctx, w.cfg, w.worktreePath)
	if unmergedErr != nil || len(unmerged) > 0 {
		outcome.Branch = ""
		outcome.PreservedPath = w.worktreePath
		outcome.FailureCode = "worktree_unresolved_conflict"
		if unmergedErr != nil {
			return outcome, fmt.Errorf("check unmerged files on %s: %w (worktree preserved at %s)", w.branch, unmergedErr, w.worktreePath)
		}
		return outcome, fmt.Errorf("refusing to deliver branch %s: unresolved merge conflicts in %s (worktree preserved at %s)", w.branch, strings.Join(unmerged, ", "), w.worktreePath)
	}

	dirty, statusErr := isWorktreeDirty(ctx, w.cfg, w.worktreePath)
	if statusErr != nil {
		dirty = true
	}

	headBeforeCommit, _ := localGit(w.cfg).Output(ctx, w.worktreePath, "rev-parse", "--verify", "HEAD")
	keepOff := dirty && w.agentCommitted(ctx, headBeforeCommit)

	if dirty && !keepOff {
		msg := formatRunCommitMessage("chore(baton): uncommitted changes from run", w.addCoAuthoredBy)
		committed, err := commitWorktreeAll(ctx, w.cfg, w.worktreePath, msg)
		if err != nil {
			outcome.Branch = ""
			outcome.PreservedPath = w.worktreePath
			outcome.FailureCode = "worktree_delivery_refused"
			return outcome, fmt.Errorf("commit run changes to branch %s: %w (worktree preserved at %s)", w.branch, err, w.worktreePath)
		}
		outcome.AutoCommitted = committed
	}

	tip, tipErr := localGit(w.cfg).Output(ctx, w.worktreePath, "rev-parse", "--verify", "HEAD")
	producedWork := tipErr != nil || tip != w.baseCommit
	dropped := !producedWork && w.createdBranch

	if w.snapshotPending && tip == w.baseCommit {
		if w.priorState == "" {
			outcome.Branch = ""
			outcome.PreservedPath = w.worktreePath
			outcome.FailureCode = "worktree_delivery_refused"
			return outcome, fmt.Errorf("refusing to record branch %s: merge with local edits was not committed (worktree preserved at %s)", w.branch, w.worktreePath)
		}
		w.userState = w.priorState
	}

	if !dropped {
		if verifyErr := w.verifyDeliveryPoint(ctx, tip); verifyErr != nil {
			outcome.Branch = ""
			outcome.PreservedPath = w.worktreePath
			outcome.FailureCode = "worktree_delivery_refused"
			return outcome, fmt.Errorf("refusing to record branch %s: %w (worktree preserved at %s)", w.branch, verifyErr, w.worktreePath)
		}
		if keepOff {
			ref, saveErr := w.saveLeftovers(ctx, tip)
			if saveErr != nil {
				outcome.Branch = ""
				outcome.PreservedPath = w.worktreePath
				outcome.FailureCode = "worktree_delivery_refused"
				return outcome, fmt.Errorf("save uncommitted leftovers for branch %s: %w (worktree preserved at %s)", w.branch, saveErr, w.worktreePath)
			}
			outcome.LeftoverRef = ref
		}
		if recErr := w.recordState(ctx, tip); recErr != nil {
			outcome.PreservedPath = w.worktreePath
			outcome.FailureCode = "worktree_delivery_refused"
			return outcome, fmt.Errorf("record branch ownership for %s: %w (worktree preserved at %s)", w.branch, recErr, w.worktreePath)
		}
	}

	keptReusable := false
	if w.reusable && !dropped && !w.readOnly {
		// Detach HEAD at tip so the task branch is never locked against user
		// checkout/merge/delete in the main repository, while keeping the slot
		// alive on disk for WarmPool and fast next-turn reuse.
		if _, detachErr := localGit(w.cfg).Combined(ctx, w.worktreePath, "update-ref", "--no-deref", "HEAD", tip, tip); detachErr == nil {
			if markErr := writeReusableWorktreeMarker(w.runEnvDir, w.gitRoot); markErr == nil {
				touchManagedWorktreeActivity(w.cfg.DataDir, w.worktreePath, time.Now())
				keptReusable = true
			}
		}
	}
	if !keptReusable {
		if removeErr := removeLocalWorktreeDir(ctx, w.cfg, w.gitRoot, w.worktreePath); removeErr != nil {
			outcome.PreservedPath = w.worktreePath
			outcome.FailureCode = "worktree_delivery_refused"
			return outcome, fmt.Errorf("remove finalized worktree for %s: %w (remains at %s)", w.branch, removeErr, w.worktreePath)
		}
		_ = os.RemoveAll(w.runEnvDir)
	}

	if w.taskModel && w.tracksState {
		outcome.deliveredObject = tip
		if dropped {
			empty, err := emptyDelivery(ctx, localGit(w.cfg), w.gitRoot)
			if err != nil {
				outcome.FailureCode = "worktree_delivery_refused"
				return outcome, err
			}
			outcome.deliveredObject = empty
		}
	}
	if dropped {
		dropBranchAndRefs(ctx, w.cfg, w.gitRoot, w.branch)
		outcome.Branch = ""
	}
	return outcome, nil
}

// An empty root commit contains no user tree or history. A commit also lets Git
// retain the accepted finish order in the delivered ref's normal reflog.
func emptyDelivery(ctx context.Context, g gitRunner, root string) (string, error) {
	tree, err := g.Output(ctx, root, "mktree")
	if err != nil {
		return "", err
	}
	g = g.Env("GIT_AUTHOR_NAME=Baton", "GIT_COMMITTER_NAME=Baton", "GIT_AUTHOR_EMAIL=baton@localhost", "GIT_COMMITTER_EMAIL=baton@localhost", "GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z")
	return g.Output(ctx, root, "-c", "commit.gpgsign=false", "commit-tree", tree, "-m", "baton: empty delivery")
}

func deliveryStamp(at time.Time, id uuid.UUID) string {
	return at.UTC().Format("20060102150405.000000") + "/" + id.String()
}

// A child may have published another successful finish while the parent was
// waiting for its task lock. Never move that reference back to the claim snapshot.
func publishTaskDelivery(ctx context.Context, g gitRunner, root, ref, object string, at time.Time, id uuid.UUID) (string, error) {
	old, _ := g.Output(ctx, root, "rev-parse", "--verify", "--quiet", ref)
	stamp := deliveryStamp(at, id)
	if old != "" {
		last, _ := g.Output(ctx, root, "reflog", "show", "-1", "--format=%gs", ref)
		if !at.IsZero() && last >= stamp {
			return old, nil
		}
	}
	_, err := g.Combined(ctx, root, "-c", "user.name=Baton", "-c", "user.email=baton@localhost", "update-ref", "--create-reflog", "-m", stamp, ref, object, old)
	if err == nil {
		legacy := strings.Replace(ref, "refs/baton/delivered/", "refs/baton/empty-tasks/", 1)
		_, err = g.Combined(ctx, root, "update-ref", "-d", legacy)
	}
	return object, err
}

func (w *localWorktreeSession) publishDelivery(ctx context.Context, object string, ack protocol.FinishRunResponse) error {
	_, err := publishTaskDelivery(ctx, localGit(w.cfg), w.gitRoot, deliveredTaskRef(w.owner.WorkspaceID, w.owner.IssueID), object, ack.FinishedAt, ack.RunID)
	return err
}

func (w *localWorktreeSession) finalizeReview(ctx context.Context, out localWorktreeOutcome) (localWorktreeOutcome, error) {
	preserve := func(err error) (localWorktreeOutcome, error) {
		out.PreservedPath = w.worktreePath
		out.FailureCode = "worktree_delivery_refused"
		return out, err
	}
	g := localGit(w.cfg)
	head, err := g.Output(ctx, w.workDir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return preserve(err)
	}
	dirty, err := isWorktreeDirty(ctx, w.cfg, w.worktreePath)
	if err != nil {
		return preserve(err)
	}
	if dirty || head != w.baseCommit {
		tree, err := stageWorktreeToTempTree(ctx, w.cfg, w.worktreePath)
		if err != nil {
			return preserve(err)
		}
		args := append(gitCommitIdentityArgs(ctx, w.cfg, w.worktreePath), "commit-tree", tree, "-p", w.baseCommit)
		// Keep the reviewer's own commits reachable, including intermediate edits.
		if head != w.baseCommit {
			args = append(args, "-p", head)
		}
		commit, err := g.Output(ctx, w.worktreePath, append(args, "-m", "baton: read-only review leftovers")...)
		if err != nil {
			return preserve(err)
		}
		ref := "refs/baton/review-leftovers/" + w.runID
		if _, err := g.Combined(ctx, w.gitRoot, "update-ref", ref, commit, ""); err != nil {
			return preserve(err)
		}
		out.LeftoverRef = ref
	}
	if err := removeLocalWorktreeDir(ctx, w.cfg, w.gitRoot, w.worktreePath); err != nil {
		return preserve(err)
	}
	_ = os.RemoveAll(w.runEnvDir)
	return out, nil
}

func (w *localWorktreeSession) checkDelivery(ctx context.Context) *deliveryRepairPlan {
	if w != nil && w.readOnly {
		return nil
	}
	if w == nil || w.aborted != nil || !w.tracksState || w.deliveryBase() == "" {
		return nil
	}
	if unmerged, err := listUnmergedPaths(ctx, w.cfg, w.worktreePath); err != nil || len(unmerged) > 0 {
		return nil
	}
	tip, err := localGit(w.cfg).Output(ctx, w.worktreePath, "rev-parse", "--verify", "HEAD")
	if err != nil || tip == "" {
		return nil
	}
	dirty, err := isWorktreeDirty(ctx, w.cfg, w.worktreePath)
	if err != nil {
		dirty = true
	}
	if !dirty && tip == w.deliveryBase() {
		return nil
	}
	// Do not offer repair if the agent reset backwards onto an ancestor of baseCommit;
	// doing so could turn a discarded baseline into a revert of the user's edits.
	if tip != w.deliveryBase() {
		if _, err := localGit(w.cfg).Combined(ctx, w.gitRoot, "merge-base", "--is-ancestor", tip, w.deliveryBase()); err == nil {
			return nil
		}
	}
	committedOnly := w.agentCommitted(ctx, tip)
	if dirty && !committedOnly && !isHeadAttachedToBranch(ctx, w.cfg, w.worktreePath, w.branch) {
		if w.repairWouldRevertBase(ctx, tip, false) {
			return nil
		}
		return &deliveryRepairPlan{
			Branch:     w.branch,
			BaseCommit: w.deliveryBase(),
			Tip:        tip,
			Reason:     fmt.Sprintf("uncommitted changes exist while HEAD is not attached to branch %s", w.branch),
		}
	}
	if verifyErr := w.verifyDeliveryPoint(ctx, tip); verifyErr != nil {
		if w.repairWouldRevertBase(ctx, tip, committedOnly) {
			return nil
		}
		plan := &deliveryRepairPlan{
			Branch:        w.branch,
			BaseCommit:    w.deliveryBase(),
			Tip:           tip,
			Reason:        verifyErr.Error(),
			CommittedOnly: committedOnly,
		}
		if committedOnly {
			leftoverTree, err := stageWorktreeToTempTree(ctx, w.cfg, w.worktreePath)
			if err != nil {
				return nil
			}
			plan.LeftoverTree = leftoverTree
		}
		return plan
	}
	return nil
}

func (w *localWorktreeSession) agentCommitted(ctx context.Context, head string) bool {
	if w.commitsAllLeftovers() || w.deliveryBase() == "" || head == "" || head == w.deliveryBase() {
		return false
	}
	_, err := localGit(w.cfg).Combined(ctx, w.worktreePath, "merge-base", "--is-ancestor", head, w.deliveryBase())
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1
}

func (w *localWorktreeSession) verifyDeliveryPoint(ctx context.Context, tip string) error {
	if !w.tracksState {
		return nil
	}
	if tip == "" {
		return errors.New("worktree has no resolvable HEAD")
	}
	branchTip, err := localGit(w.cfg).Output(ctx, w.gitRoot, "rev-parse", "--verify", "refs/heads/"+w.branch)
	if err != nil {
		return fmt.Errorf("resolve branch %s: %w", w.branch, err)
	}
	if branchTip != tip {
		return fmt.Errorf("worktree HEAD is %s while branch %s points at %s", shortSHA(tip), w.branch, shortSHA(branchTip))
	}
	if w.deliveryBase() == "" {
		return fmt.Errorf("branch %s has no baseline commit", w.branch)
	}
	if _, err := localGit(w.cfg).Combined(ctx, w.gitRoot, "merge-base", "--is-ancestor", w.deliveryBase(), tip); err != nil {
		return fmt.Errorf("delivered commit %s no longer contains starting commit %s", shortSHA(tip), shortSHA(w.deliveryBase()))
	}
	return nil
}

func (w *localWorktreeSession) repairWouldRevertBase(ctx context.Context, tip string, committedOnly bool) bool {
	mergeBase, err := localGit(w.cfg).Output(ctx, w.gitRoot, "merge-base", tip, w.deliveryBase())
	if err != nil || mergeBase == "" {
		return true
	}
	candidateTree := tip + "^{tree}"
	if !committedOnly {
		staged, err := stageWorktreeToTempTree(ctx, w.cfg, w.worktreePath)
		if err != nil {
			return true
		}
		candidateTree = staged
	}
	rawDiff, err := localGit(w.cfg).Raw(ctx, w.gitRoot, "diff", "--name-only", "-z", mergeBase, w.deliveryBase())
	if err != nil {
		return true
	}
	if len(rawDiff) == 0 {
		return false
	}
	scratchDir, err := os.MkdirTemp("", "baton-repair-check-*")
	if err != nil {
		return true
	}
	defer os.RemoveAll(scratchDir)

	for _, rawPath := range bytes.Split(bytes.TrimSuffix(rawDiff, []byte{0}), []byte{0}) {
		relPath := string(rawPath)
		if relPath == "" {
			continue
		}
		baseMode := gitTreeEntryMode(ctx, w.cfg, w.gitRoot, w.deliveryBase(), relPath)
		candMode := gitTreeEntryMode(ctx, w.cfg, w.gitRoot, candidateTree, relPath)
		if baseMode == "" || candMode != baseMode {
			return true
		}
		if baseMode != "100644" && baseMode != "100755" {
			return true
		}
		baseBlob, ok := gitReadBlob(ctx, w.cfg, w.gitRoot, w.deliveryBase(), relPath)
		if !ok {
			return true
		}
		candBlob, ok := gitReadBlob(ctx, w.cfg, w.gitRoot, candidateTree, relPath)
		if !ok {
			return true
		}
		if bytes.Equal(baseBlob, candBlob) {
			continue
		}
		ancestorBlob, hasAncestor := gitReadBlob(ctx, w.cfg, w.gitRoot, mergeBase, relPath)
		if !hasAncestor {
			ancestorBlob = nil
		}
		merged, clean := mergeThreeWayBlobs(ctx, w.cfg, scratchDir, candBlob, ancestorBlob, baseBlob)
		if !clean || !bytes.Equal(merged, candBlob) {
			return true
		}
	}
	return false
}

func (w *localWorktreeSession) saveLeftovers(ctx context.Context, tip string) (string, error) {
	tree, err := stageWorktreeToTempTree(ctx, w.cfg, w.worktreePath)
	if err != nil {
		return "", err
	}
	tipTree, err := localGit(w.cfg).Output(ctx, w.worktreePath, "rev-parse", "--verify", tip+"^{tree}")
	if err != nil {
		return "", fmt.Errorf("resolve tip tree %s: %w", shortSHA(tip), err)
	}
	if tree == tipTree {
		return "", nil
	}
	changed, err := localGit(w.cfg).Output(ctx, w.worktreePath, "diff", "--name-status", "--no-renames", tipTree, tree)
	if err != nil {
		return "", fmt.Errorf("list leftover files: %w", err)
	}
	files := strings.Split(changed, "\n")
	msg := formatLeftoverCommitMessage(w.branch, files)
	args := append(gitCommitIdentityArgs(ctx, w.cfg, w.worktreePath), "commit-tree", tree, "-p", tip, "-m", msg)
	commit, err := localGit(w.cfg).Output(ctx, w.worktreePath, args...)
	if err != nil || commit == "" {
		return "", fmt.Errorf("create leftover commit: %w", err)
	}
	key := shortUUIDSegment(w.runID)
	if key == "" {
		key = shortSHA(commit)
	}
	ref := leftoverRefPrefix + w.branch + "/" + key
	if _, err := localGit(w.cfg).Combined(ctx, w.gitRoot, "update-ref", ref, commit, ""); err != nil {
		ref = leftoverRefPrefix + w.branch + "/" + key + "-" + shortSHA(commit)
		if out, err := localGit(w.cfg).Combined(ctx, w.gitRoot, "update-ref", ref, commit, ""); err != nil {
			return "", fmt.Errorf("update leftover ref %s: %s: %w", ref, redactGitDiagnostic(out), err)
		}
	}
	return ref, nil
}

func formatLeftoverCommitMessage(branch string, files []string) string {
	var b strings.Builder
	b.WriteString("baton: uncommitted leftovers from run\n\n")
	fmt.Fprintf(&b, "The agent created its own commits on %s, so uncommitted files were saved off-branch.\n", branch)
	b.WriteString("Inspect with `git show --stat <ref>` or recover files with `git restore --source=<ref> -- <path>`.\n\n")
	for i, file := range files {
		if i == localWorktreeMaxLeftoverList {
			fmt.Fprintf(&b, "...and %d more\n", len(files)-i)
			break
		}
		b.WriteString(file + "\n")
	}
	return b.String()
}

func (w *localWorktreeSession) recordState(ctx context.Context, checkpoint string) error {
	if !w.tracksState || !w.owner.valid() || w.userState == "" || checkpoint == "" {
		return nil
	}
	var msg strings.Builder
	msg.WriteString("baton: local worktree branch state\n\n")
	fmt.Fprintf(&msg, "%s: %s\n", ownerTrailerWorkspace, w.owner.WorkspaceID)
	if w.targetBranch != "" {
		fmt.Fprintf(&msg, "Baton-Target-Branch: %s\n", w.targetBranch)
	}
	if w.parentStarted {
		msg.WriteString("Baton-Parent-Start: true\n")
	}
	if !w.owner.taskModel {
		fmt.Fprintf(&msg, "%s: %s\n", ownerTrailerAgent, w.owner.AgentID)
	}
	fmt.Fprintf(&msg, "%s: %s\n", ownerTrailerIssue, w.owner.IssueID)

	args := append(gitCommitIdentityArgs(ctx, w.cfg, w.gitRoot),
		"commit-tree", w.userState+"^{tree}", "-p", w.userState, "-p", checkpoint, "-m", msg.String())
	record, err := localGit(w.cfg).Output(ctx, w.gitRoot, args...)
	if err != nil || record == "" {
		return fmt.Errorf("write branch state commit: %w", err)
	}
	if out, err := localGit(w.cfg).Combined(ctx, w.gitRoot, "update-ref", localStateRefPrefix+w.branch, record); err != nil {
		return fmt.Errorf("update branch state ref: %s: %w", redactGitDiagnostic(out), err)
	}
	return nil
}

func checkUntrackedReplayLimits(ctx context.Context, cfg WorkspaceConfig, gitRoot string) error {
	raw, err := localGit(cfg).Raw(ctx, gitRoot, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return &PreparationError{"worktree_replay_failed", fmt.Sprintf("list untracked files: %v", err)}
	}
	if len(raw) == 0 {
		return nil
	}
	var count int
	var totalBytes int64
	for _, entry := range bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0}) {
		rel := string(entry)
		if rel == "" || isBatonSidecarRelPath(rel) {
			continue
		}
		count++
		if count > localWorktreeMaxUntrackedNum {
			return &PreparationError{"worktree_untracked_limit",
				fmt.Sprintf("untracked files exceed %d-file worktree replay limit; add build artifacts to .gitignore", localWorktreeMaxUntrackedNum)}
		}
		info, err := os.Lstat(filepath.Join(gitRoot, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		if info.Mode().IsRegular() {
			totalBytes += info.Size()
			if totalBytes > localWorktreeMaxUntrackedByte {
				return &PreparationError{"worktree_untracked_limit",
					fmt.Sprintf("untracked files exceed %d MiB worktree replay limit; add large artifacts to .gitignore", localWorktreeMaxUntrackedByte>>20)}
			}
		}
	}
	return nil
}

func relativeDirInsideRoot(gitRoot, dir string) (string, error) {
	rootInfo, err := os.Stat(gitRoot)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(dir)
	var parts []string
	for {
		info, err := os.Stat(cur)
		if err != nil {
			return "", err
		}
		if os.SameFile(info, rootInfo) {
			if len(parts) == 0 {
				return ".", nil
			}
			slices.Reverse(parts)
			return filepath.Join(parts...), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", errors.New("directory is not inside repository root")
		}
		parts = append(parts, filepath.Base(cur))
		cur = parent
	}
}

func isBatonSidecarRelPath(rel string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if part == ".baton" {
			return true
		}
	}
	return false
}

func captureUserWorkingSnapshot(ctx context.Context, cfg WorkspaceConfig, gitRoot, runEnvDir, headSHA string) (string, error) {
	// Clean-tree fast path: skip copying .git/index, git add -A, and write-tree when
	// there are no staged, unstaged, or untracked changes outside .baton/.
	if statusOut, err := localGit(cfg).Output(ctx, gitRoot, "status", "--porcelain=v1", "--untracked-files=normal", "--", ".", ":(exclude,glob)**/.baton/**"); err == nil && statusOut == "" {
		args := append(gitCommitIdentityArgs(ctx, cfg, gitRoot), "commit-tree", headSHA+"^{tree}", "-p", headSHA, "-m", "baton: local directory snapshot")
		if snapshot, commitErr := localGit(cfg).Output(ctx, gitRoot, args...); commitErr == nil && snapshot != "" {
			return snapshot, nil
		}
	}

	indexPath := filepath.Join(runEnvDir, localWorktreeSnapshotIndex)
	_ = os.Remove(indexPath)
	defer os.Remove(indexPath)

	env := []string{"GIT_INDEX_FILE=" + indexPath}
	seeded := seedPrivateSnapshotIndex(ctx, cfg, gitRoot, indexPath)
	addArgs := []string{"add", "-A", "--", ":(exclude,glob)**/.baton/**"}
	if out, err := localGit(cfg).Env(env...).Combined(ctx, gitRoot, addArgs...); err != nil {
		if !seeded {
			return "", fmt.Errorf("stage snapshot: %s: %w", redactGitDiagnostic(out), err)
		}
		if out, err := localGit(cfg).Env(env...).Combined(ctx, gitRoot, "read-tree", headSHA); err != nil {
			return "", fmt.Errorf("seed snapshot from HEAD: %s: %w", redactGitDiagnostic(out), err)
		}
		if out, err := localGit(cfg).Env(env...).Combined(ctx, gitRoot, addArgs...); err != nil {
			return "", fmt.Errorf("stage snapshot after rebuild: %s: %w", redactGitDiagnostic(out), err)
		}
	}
	tree, err := localGit(cfg).Env(env...).Output(ctx, gitRoot, "write-tree")
	if err != nil || tree == "" {
		return "", fmt.Errorf("write snapshot tree: %w", err)
	}
	args := append(gitCommitIdentityArgs(ctx, cfg, gitRoot), "commit-tree", tree, "-p", headSHA, "-m", "baton: local directory snapshot")
	snapshot, err := localGit(cfg).Output(ctx, gitRoot, args...)
	if err != nil || snapshot == "" {
		return "", fmt.Errorf("commit snapshot tree: %w", err)
	}
	return snapshot, nil
}

func seedPrivateSnapshotIndex(ctx context.Context, cfg WorkspaceConfig, gitRoot, dst string) bool {
	src, err := localGit(cfg).Output(ctx, gitRoot, "rev-parse", "--git-path", "index")
	if err != nil || src == "" {
		return false
	}
	if !filepath.IsAbs(src) {
		src = filepath.Join(gitRoot, src)
	}
	in, err := os.Open(src)
	if err != nil {
		return false
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return false
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil || os.Chtimes(dst, info.ModTime(), info.ModTime()) != nil {
		_ = os.Remove(dst)
		return false
	}
	return true
}

func resolveLocalBranchPlan(ctx context.Context, cfg WorkspaceConfig, gitRoot string, bundle *protocol.RunExecutionBundle, headSHA string) localBranchPlan {
	var agentName, issueKey, runID string
	var owner worktreeOwner
	if bundle != nil {
		agentName = bundle.Agent.Name
		issueKey = bundle.Issue.Identifier
		if issueKey == "" && bundle.Run.IssueID.String() != "00000000-0000-0000-0000-000000000000" {
			issueKey = shortUUIDSegment(bundle.Run.IssueID.String())
		}
		runID = bundle.Run.ID.String()
		if bundle.Run.WorkspaceID.String() != "00000000-0000-0000-0000-000000000000" &&
			bundle.Run.AgentID.String() != "00000000-0000-0000-0000-000000000000" &&
			bundle.Run.IssueID.String() != "00000000-0000-0000-0000-000000000000" {
			owner = worktreeOwner{
				WorkspaceID: bundle.Run.WorkspaceID.String(),
				AgentID:     bundle.Run.AgentID.String(),
				IssueID:     bundle.Run.IssueID.String(),
			}
		}
	}
	taskModel := bundle != nil && bundle.BranchModel == protocol.BranchModelTask
	if taskModel {
		owner.taskModel = true
		owner.AgentID = ""
	}
	agentSeg := sanitizeBranchSegment(agentName, "")
	if agentSeg == "" {
		if owner.AgentID != "" {
			agentSeg = "agent-" + shortUUIDSegment(owner.AgentID)
		} else {
			agentSeg = "agent"
		}
	}
	fallback := localBranchPlan{
		taskModel: taskModel,
		name:      fmt.Sprintf("baton/%s/%s", agentSeg, shortUUIDSegment(runID)),
		base:      headSHA,
	}
	if issueKey == "" || !owner.valid() {
		return fallback
	}
	preferred := fmt.Sprintf("baton/%s/%s", agentSeg, sanitizeBranchSegment(issueKey, shortUUIDSegment(owner.IssueID)))
	if taskModel {
		preferred = "baton/" + sanitizeBranchSegment(issueKey, shortUUIDSegment(owner.IssueID))
	}
	for _, candidate := range []string{preferred, preferred + "-" + owner.fingerprint()} {
		if plan, ok := planConversationBranch(ctx, cfg, gitRoot, candidate, headSHA, owner); ok {
			return plan
		}
	}
	return fallback
}

func ownedTaskTip(ctx context.Context, cfg WorkspaceConfig, root, workspaceID string, issue protocol.RelatedIssue) (string, string) {
	owner := worktreeOwner{taskModel: true, WorkspaceID: workspaceID, IssueID: issue.ID.String()}
	name := "baton/" + sanitizeBranchSegment(issue.Identifier, shortUUIDSegment(owner.IssueID))
	for _, branch := range []string{name, name + "-" + owner.fingerprint()} {
		tip, err := localGit(cfg).Output(ctx, root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
		if err != nil {
			continue
		}
		if _, ok := readVerifiedBranchRecord(ctx, cfg, root, branch, tip, owner); ok {
			return branch, tip
		}
	}
	return "", ""
}

func planConversationBranch(ctx context.Context, cfg WorkspaceConfig, gitRoot, name, headSHA string, owner worktreeOwner) (localBranchPlan, bool) {
	plan := localBranchPlan{
		taskModel:      owner.taskModel,
		name:           name,
		base:           headSHA,
		conversational: true,
		tracksState:    true,
		owner:          owner,
	}
	tip, err := localGit(cfg).Output(ctx, gitRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	if err != nil || tip == "" {
		return plan, true
	}
	record, owned := readVerifiedBranchRecord(ctx, cfg, gitRoot, name, tip, owner)
	if !owned {
		return localBranchPlan{}, false
	}
	plan.targetBranch = record.targetBranch
	plan.parentStarted = record.parentStarted
	// If the user merged the branch into HEAD, reset cleanly from current HEAD.
	if _, err := localGit(cfg).Combined(ctx, gitRoot, "merge-base", "--is-ancestor", "refs/heads/"+name, "HEAD"); err == nil {
		plan.reset = true
		return plan, true
	}
	plan.base = tip
	plan.continues = true
	plan.priorState = record.state
	return plan, true
}

func readVerifiedBranchRecord(ctx context.Context, cfg WorkspaceConfig, gitRoot, branch, tip string, owner worktreeOwner) (localBranchRecord, bool) {
	refCommit, err := localGit(cfg).Output(ctx, gitRoot, "rev-parse", "--verify", "--quiet", localStateRefPrefix+branch)
	if err != nil || refCommit == "" {
		return localBranchRecord{}, false
	}
	raw, err := localGit(cfg).Output(ctx, gitRoot, "show", "-s", "--format=%P%n%B", refCommit)
	if err != nil {
		return localBranchRecord{}, false
	}
	parentLine, body, ok := strings.Cut(raw, "\n")
	if !ok {
		return localBranchRecord{}, false
	}
	parents := strings.Fields(parentLine)
	if len(parents) < 2 {
		return localBranchRecord{}, false
	}
	rec := localBranchRecord{state: parents[0], checkpoint: parents[1]}
	rec.owner.taskModel = true
	for line := range strings.SplitSeq(body, "\n") {
		k, v, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Baton-Target-Branch":
			rec.targetBranch = v
		case "Baton-Parent-Start":
			rec.parentStarted = v == "true"
		case ownerTrailerWorkspace:
			rec.owner.WorkspaceID = v
		case ownerTrailerAgent:
			rec.owner.taskModel = false
			rec.owner.AgentID = v
		case ownerTrailerIssue:
			rec.owner.IssueID = v
		}
	}
	if rec.owner != owner || rec.checkpoint == "" {
		return localBranchRecord{}, false
	}
	if _, err := localGit(cfg).Combined(ctx, gitRoot, "merge-base", "--is-ancestor", rec.checkpoint, tip); err != nil {
		return localBranchRecord{}, false
	}
	return rec, true
}

func isReusableWorktreeSlot(runEnvDir string) bool {
	info, err := os.Lstat(filepath.Join(runEnvDir, localWorktreeReusableMarker))
	return err == nil && info.Mode().IsRegular()
}

func writeReusableWorktreeMarker(runEnvDir, gitRoot string) error {
	return os.WriteFile(filepath.Join(runEnvDir, localWorktreeReusableMarker), []byte(gitRoot+"\n"), 0600)
}

func detachManagedWorktreesForBranch(ctx context.Context, cfg WorkspaceConfig, gitRoot, branch, keepPath string) error {
	raw, err := localGit(cfg).Output(ctx, gitRoot, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	managed, err := canonicalPath(filepath.Join(cfg.DataDir, "worktrees"))
	if err != nil {
		return err
	}
	keepReal := keepPath
	if resolved, rErr := filepath.EvalSymlinks(keepPath); rErr == nil {
		keepReal = resolved
	}
	var checkout, tip string
	for field := range strings.SplitSeq(raw, "\x00") {
		key, value, _ := strings.Cut(field, " ")
		switch key {
		case "worktree":
			checkout = value
			tip = ""
		case "HEAD":
			tip = value
		case "branch":
			if value != "refs/heads/"+branch {
				continue
			}
			checkoutReal := checkout
			if resolved, rErr := filepath.EvalSymlinks(checkout); rErr == nil {
				checkoutReal = resolved
			}
			if keepPath != "" && checkoutReal == keepReal {
				continue
			}
			if !insideManagedDirectory(managed, checkout) {
				return &PreparationError{"worktree_branch_checked_out", fmt.Sprintf("task branch %s is checked out in %s; switch that checkout to another branch and retry", branch, checkout)}
			}
			if _, err := localGit(cfg).Combined(ctx, checkout, "update-ref", "--no-deref", "HEAD", tip, tip); err != nil {
				return err
			}
		}
	}
	return nil
}

// reuseLocalWorktreeForPlan re-attaches a clean detached-HEAD slot worktree to
// plan.name without recreating the worktree from scratch, preserving the directory
// path so parked WarmPool sessions reuse the same working tree.
func reuseLocalWorktreeForPlan(ctx context.Context, cfg WorkspaceConfig, gitRoot, wtPath string, plan localBranchPlan) (string, bool, bool, error) {
	if plan.taskModel {
		if err := detachManagedWorktreesForBranch(ctx, cfg, gitRoot, plan.name, wtPath); err != nil {
			var prep *PreparationError
			if errors.As(err, &prep) {
				return "", false, false, prep
			}
			return "", false, false, nil
		}
	}
	commonDir, err := localGit(cfg).Output(ctx, gitRoot, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || commonDir == "" {
		return "", false, false, nil
	}
	wtCommonDir, err := localGit(cfg).Output(ctx, wtPath, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || filepath.Clean(wtCommonDir) != filepath.Clean(commonDir) {
		return "", false, false, nil
	}
	if dirty, err := isWorktreeDirty(ctx, cfg, wtPath); err != nil || dirty {
		return "", false, false, nil
	}
	if unmerged, err := listUnmergedPaths(ctx, cfg, wtPath); err != nil || len(unmerged) > 0 {
		return "", false, false, nil
	}
	var args []string
	switch {
	case plan.continues:
		args = []string{"checkout", plan.name}
	case plan.reset:
		args = []string{"checkout", "-B", plan.name, plan.base}
	default:
		args = []string{"checkout", "-b", plan.name, plan.base}
	}
	if _, err := localGit(cfg).Combined(ctx, wtPath, args...); err != nil {
		return "", false, false, nil
	}
	return plan.name, !plan.continues && !(plan.taskModel && plan.reset), true, nil
}

func addLocalWorktreeForPlan(ctx context.Context, cfg WorkspaceConfig, gitRoot, wtPath string, plan localBranchPlan, runID string) (string, bool, error) {
	if plan.taskModel {
		if err := detachManagedWorktreesForBranch(ctx, cfg, gitRoot, plan.name, ""); err != nil {
			return "", false, err
		}
	}
	var args []string
	switch {
	case plan.continues:
		args = []string{"worktree", "add", "--", wtPath, plan.name}
	case plan.reset:
		args = []string{"worktree", "add", "-B", plan.name, "--", wtPath, plan.base}
	default:
		args = []string{"worktree", "add", "-b", plan.name, "--", wtPath, plan.base}
	}
	out, err := localGit(cfg).Combined(ctx, gitRoot, args...)
	if err == nil {
		return plan.name, !plan.continues && !(plan.taskModel && plan.reset), nil
	}
	if plan.taskModel || !isBranchUnavailableError(out) {
		return "", false, fmt.Errorf("git worktree add failed: %s: %w", redactGitDiagnostic(out), err)
	}
	alt := plan.altName(runID)
	stamp := time.Now().Unix()
	for i := range localWorktreeMaxFallbackTry {
		name := alt
		if i == 1 {
			name = fmt.Sprintf("%s-%d", alt, stamp)
		} else if i > 1 {
			name = fmt.Sprintf("%s-%d-%d", alt, stamp, i)
		}
		out, err = localGit(cfg).Combined(ctx, gitRoot, "worktree", "add", "-b", name, "--", wtPath, plan.base)
		if err == nil {
			return name, true, nil
		}
		if !isBranchUnavailableError(out) {
			break
		}
	}
	return "", false, fmt.Errorf("git worktree add fallback failed: %s: %w", redactGitDiagnostic(out), err)
}

func isBranchUnavailableError(output string) bool {
	lower := strings.ToLower(output)
	return strings.Contains(lower, "already exists") ||
		strings.Contains(lower, "already checked out") ||
		strings.Contains(lower, "already used by worktree")
}

func replayUserWorkingSnapshot(ctx context.Context, cfg WorkspaceConfig, wtPath string, plan localBranchPlan, snapshot string) ([]string, error) {
	if plan.parentStarted {
		return nil, nil
	}
	carried := plan.base
	if plan.continues {
		var err error
		carried, err = normalizeReplayBaseline(ctx, cfg, wtPath, plan.priorState, snapshot)
		if err != nil {
			return nil, err
		}
	}
	if carried == "" {
		return nil, fmt.Errorf("missing baseline to replay local changes for %s", plan.name)
	}
	if _, err := localGit(cfg).Combined(ctx, wtPath, "diff", "--quiet", carried, snapshot); err == nil {
		return nil, nil
	}
	args := append(gitCommitIdentityArgs(ctx, cfg, wtPath), "commit-tree", snapshot+"^{tree}", "-p", carried, "-m", "baton: incremental local edits")
	increment, err := localGit(cfg).Output(ctx, wtPath, args...)
	if err != nil || increment == "" {
		return nil, fmt.Errorf("build replay increment: %w", err)
	}
	out, pickErr := localGit(cfg).Combined(ctx, wtPath, "cherry-pick", "--no-commit", increment)
	if pickErr == nil {
		return nil, nil
	}
	conflicts, listErr := listUnmergedPaths(ctx, cfg, wtPath)
	if listErr != nil || len(conflicts) == 0 || !plan.continues {
		_, _ = localGit(cfg).Combined(ctx, wtPath, "cherry-pick", "--abort")
		return nil, fmt.Errorf("replay local edits into worktree: %s: %w", redactGitDiagnostic(out), pickErr)
	}
	// Clear sequencer state while keeping conflict markers in the working tree for the agent.
	_, _ = localGit(cfg).Combined(ctx, wtPath, "cherry-pick", "--quit")
	return conflicts, nil
}

func normalizeReplayBaseline(ctx context.Context, cfg WorkspaceConfig, wtPath, priorState, snapshot string) (string, error) {
	prevLine, err := localGit(cfg).Output(ctx, wtPath, "rev-list", "--first-parent", "--parents", "--min-parents=1", "--max-parents=1", "--max-count=1", priorState)
	if err != nil {
		return "", fmt.Errorf("read previous local snapshot: %w", err)
	}
	fields := strings.Fields(prevLine)
	if len(fields) != 2 {
		return "", errors.New("previous local snapshot is missing its HEAD parent")
	}
	previousSnapshot, previousHead := fields[0], fields[1]
	currentHead, err := localGit(cfg).Output(ctx, wtPath, "rev-parse", "--verify", snapshot+"^1")
	if err != nil || currentHead == "" {
		return "", fmt.Errorf("read current snapshot HEAD: %w", err)
	}
	if previousHead == currentHead {
		return priorState, nil
	}
	if _, err := localGit(cfg).Combined(ctx, wtPath, "diff", "--quiet", previousHead, previousSnapshot); err == nil {
		return currentHead, nil
	}
	mergedRaw, err := localGit(cfg).Raw(ctx, wtPath,
		"merge-tree", "--write-tree", "--name-only", "--messages", "-z",
		"--merge-base="+previousHead, currentHead, previousSnapshot)
	treeBytes, _, hasTree := bytes.Cut(mergedRaw, []byte{0})
	tree := strings.TrimSpace(string(treeBytes))
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			paths := parseMergeTreeConflictPaths(mergedRaw)
			if len(paths) == 0 {
				return currentHead, nil
			}
			tree, err = replaceConflictedTreePaths(ctx, cfg, wtPath, tree, currentHead, paths)
			if err != nil {
				return "", err
			}
		} else {
			return "", fmt.Errorf("normalize previous local edits onto new HEAD (requires Git 2.40+): %w", err)
		}
	}
	if !hasTree || tree == "" {
		return "", errors.New("normalized snapshot merge produced no tree")
	}
	args := append(gitCommitIdentityArgs(ctx, cfg, wtPath), "commit-tree", tree, "-p", currentHead, "-m", "baton: normalized local baseline")
	baseline, err := localGit(cfg).Output(ctx, wtPath, args...)
	if err != nil || baseline == "" {
		return "", fmt.Errorf("commit normalized baseline: %w", err)
	}
	return baseline, nil
}

func parseMergeTreeConflictPaths(output []byte) []string {
	// `git merge-tree --write-tree --name-only --messages -z` format:
	// <tree>\0<conflicted-path-1>\0...<conflicted-path-n>\0\0<messages...>
	_, rest, ok := bytes.Cut(output, []byte{0})
	if !ok {
		return nil
	}
	var paths []string
	seen := make(map[string]bool)
	for len(rest) > 0 {
		token, next, found := bytes.Cut(rest, []byte{0})
		if len(token) == 0 {
			break
		}
		p := string(token)
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
		if !found {
			break
		}
		rest = next
	}
	slices.Sort(paths)
	return paths
}

func replaceConflictedTreePaths(ctx context.Context, cfg WorkspaceConfig, wtPath, tree, currentHead string, paths []string) (string, error) {
	tmpFile, err := os.CreateTemp("", "baton-norm-index-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	_ = os.Remove(tmpPath)
	defer os.Remove(tmpPath)

	env := []string{"GIT_INDEX_FILE=" + tmpPath}
	if out, err := localGit(cfg).Env(env...).Combined(ctx, wtPath, "read-tree", tree); err != nil {
		return "", fmt.Errorf("load merged tree: %s: %w", redactGitDiagnostic(out), err)
	}
	for _, rel := range paths {
		mode, obj, exists := gitTreeEntry(ctx, cfg, wtPath, currentHead, rel)
		if !exists {
			_, _ = localGit(cfg).Env(env...).Combined(ctx, wtPath, "update-index", "--force-remove", "--", rel)
			continue
		}
		if out, err := localGit(cfg).Env(env...).Combined(ctx, wtPath, "update-index", "--add", "--cacheinfo", fmt.Sprintf("%s,%s,%s", mode, obj, rel)); err != nil {
			return "", fmt.Errorf("replace conflicted path %q: %s: %w", rel, redactGitDiagnostic(out), err)
		}
	}
	return localGit(cfg).Env(env...).Output(ctx, wtPath, "write-tree")
}

func commitWorktreeBaseline(ctx context.Context, cfg WorkspaceConfig, wtPath string, continued bool) (string, error) {
	msg := "chore(baton): baseline from local directory"
	if continued {
		msg = "chore(baton): local directory updates since previous run"
	}
	if _, err := commitWorktreeAll(ctx, cfg, wtPath, msg); err != nil {
		return "", err
	}
	return localGit(cfg).Output(ctx, wtPath, "rev-parse", "--verify", "HEAD")
}

func commitWorktreeAll(ctx context.Context, cfg WorkspaceConfig, wtPath, message string) (bool, error) {
	if out, err := localGit(cfg).Combined(ctx, wtPath, "add", "-A"); err != nil {
		return false, fmt.Errorf("git add: %s: %w", redactGitDiagnostic(out), err)
	}
	args := append(gitCommitIdentityArgs(ctx, cfg, wtPath), "commit", "--no-verify")
	args = append(args, "-m", message)
	if out, err := localGit(cfg).Combined(ctx, wtPath, args...); err != nil {
		if strings.Contains(out, "nothing to commit") {
			return false, nil
		}
		return false, fmt.Errorf("git commit: %s: %w", redactGitDiagnostic(out), err)
	}
	return true, nil
}

func stageWorktreeToTempTree(ctx context.Context, cfg WorkspaceConfig, wtPath string) (string, error) {
	tmpFile, err := os.CreateTemp("", "baton-stage-index-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	_ = os.Remove(tmpPath)
	defer os.Remove(tmpPath)

	env := []string{"GIT_INDEX_FILE=" + tmpPath}
	if out, err := localGit(cfg).Env(env...).Combined(ctx, wtPath, "read-tree", "HEAD"); err != nil {
		return "", fmt.Errorf("read-tree HEAD: %s: %w", redactGitDiagnostic(out), err)
	}
	if out, err := localGit(cfg).Env(env...).Combined(ctx, wtPath, "add", "-A"); err != nil {
		return "", fmt.Errorf("stage worktree: %s: %w", redactGitDiagnostic(out), err)
	}
	return localGit(cfg).Env(env...).Output(ctx, wtPath, "write-tree")
}

func isWorktreeDirty(ctx context.Context, cfg WorkspaceConfig, wtPath string) (bool, error) {
	out, err := localGit(cfg).Output(ctx, wtPath, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

func isHeadAttachedToBranch(ctx context.Context, cfg WorkspaceConfig, wtPath, branch string) bool {
	ref, err := localGit(cfg).Output(ctx, wtPath, "symbolic-ref", "--quiet", "HEAD")
	return err == nil && ref == "refs/heads/"+branch
}

func listUnmergedPaths(ctx context.Context, cfg WorkspaceConfig, wtPath string) ([]string, error) {
	raw, err := localGit(cfg).Raw(ctx, wtPath, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var out []string
	for _, entry := range bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0}) {
		if len(entry) > 0 {
			out = append(out, string(entry))
		}
	}
	slices.Sort(out)
	return out, nil
}

func removeLocalWorktreeDir(ctx context.Context, cfg WorkspaceConfig, gitRoot, wtPath string) error {
	_, gitErr := localGit(cfg).Combined(ctx, gitRoot, "worktree", "remove", "--force", "--", wtPath)
	if gitErr == nil {
		if _, statErr := os.Lstat(wtPath); errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
	}
	rmErr := os.RemoveAll(wtPath)
	_, _ = localGit(cfg).Combined(ctx, gitRoot, "worktree", "prune")
	if _, statErr := os.Lstat(wtPath); errors.Is(statErr, os.ErrNotExist) {
		return nil
	}
	return errors.Join(gitErr, rmErr)
}

func dropBranchAndRefs(ctx context.Context, cfg WorkspaceConfig, gitRoot, branch string) {
	if branch == "" {
		return
	}
	_, _ = localGit(cfg).Combined(ctx, gitRoot, "branch", "-D", "--", branch)
	_, _ = localGit(cfg).Combined(ctx, gitRoot, "update-ref", "-d", localStateRefPrefix+branch)
	deleteBranchLeftoverRefs(ctx, cfg, gitRoot, branch)
}

func deleteBranchLeftoverRefs(ctx context.Context, cfg WorkspaceConfig, gitRoot, branch string) {
	prefix := leftoverRefPrefix + branch + "/"
	out, err := localGit(cfg).Output(ctx, gitRoot, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil || out == "" {
		return
	}
	for ref := range strings.SplitSeq(out, "\n") {
		ref = strings.TrimSpace(ref)
		key, ok := strings.CutPrefix(ref, prefix)
		if !ok || key == "" || strings.Contains(key, "/") {
			continue
		}
		_, _ = localGit(cfg).Combined(ctx, gitRoot, "update-ref", "-d", ref)
	}
}

func pruneOrphanedLocalRefs(ctx context.Context, cfg WorkspaceConfig, gitRoot string) {
	// Single-pass ref scan + batched stdin deletion avoids O(branches) git show-ref
	// subprocesses inside the exclusive repository lock.
	out, err := localGit(cfg).Output(ctx, gitRoot, "for-each-ref", "--format=%(refname)", "refs/heads/", localStateRefPrefix, leftoverRefPrefix)
	if err != nil || out == "" {
		return
	}
	heads := make(map[string]struct{})
	var stateRefs, leftoverRefs []string
	for ref := range strings.SplitSeq(out, "\n") {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			heads[strings.TrimPrefix(ref, "refs/heads/")] = struct{}{}
		case strings.HasPrefix(ref, localStateRefPrefix):
			stateRefs = append(stateRefs, ref)
		case strings.HasPrefix(ref, leftoverRefPrefix):
			leftoverRefs = append(leftoverRefs, ref)
		}
	}
	var deletions strings.Builder
	for _, ref := range stateRefs {
		branch := strings.TrimPrefix(ref, localStateRefPrefix)
		if branch == "" {
			continue
		}
		if _, ok := heads[branch]; !ok {
			deletions.WriteString("delete ")
			deletions.WriteString(ref)
			deletions.WriteByte('\n')
		}
	}
	for _, ref := range leftoverRefs {
		rest := strings.TrimPrefix(ref, leftoverRefPrefix)
		slash := strings.LastIndexByte(rest, '/')
		if slash <= 0 {
			continue
		}
		branch := rest[:slash]
		if _, ok := heads[branch]; !ok {
			deletions.WriteString("delete ")
			deletions.WriteString(ref)
			deletions.WriteByte('\n')
		}
	}
	if deletions.Len() == 0 {
		return
	}
	_, _ = localGit(cfg).CombinedInput(ctx, gitRoot, deletions.String(), "update-ref", "--stdin")
}

func gitTreeEntry(ctx context.Context, cfg WorkspaceConfig, dir, treeish, relPath string) (mode, hash string, ok bool) {
	out, err := localGit(cfg).Output(ctx, dir, "ls-tree", "-z", treeish, "--", ":(literal)"+relPath)
	if err != nil || out == "" {
		return "", "", false
	}
	meta, _, found := strings.Cut(out, "\t")
	if !found {
		return "", "", false
	}
	fields := strings.Fields(meta)
	if len(fields) < 3 {
		return "", "", false
	}
	return fields[0], fields[2], true
}

func gitTreeEntryMode(ctx context.Context, cfg WorkspaceConfig, dir, treeish, relPath string) string {
	mode, _, ok := gitTreeEntry(ctx, cfg, dir, treeish, relPath)
	if !ok {
		return ""
	}
	return mode
}

func gitReadBlob(ctx context.Context, cfg WorkspaceConfig, dir, treeish, relPath string) ([]byte, bool) {
	_, hash, ok := gitTreeEntry(ctx, cfg, dir, treeish, relPath)
	if !ok {
		return nil, false
	}
	data, err := localGit(cfg).Raw(ctx, dir, "cat-file", "blob", hash)
	if err != nil {
		return nil, false
	}
	return data, true
}

func mergeThreeWayBlobs(ctx context.Context, cfg WorkspaceConfig, scratchDir string, ours, base, theirs []byte) ([]byte, bool) {
	write := func(name string, data []byte) (string, error) {
		p := filepath.Join(scratchDir, name)
		return p, os.WriteFile(p, data, 0600)
	}
	oursPath, err1 := write("ours", ours)
	basePath, err2 := write("base", base)
	theirsPath, err3 := write("theirs", theirs)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, false
	}
	merged, err := localGit(cfg).Raw(ctx, scratchDir, "merge-file", "-p", oursPath, basePath, theirsPath)
	if err != nil {
		return nil, false
	}
	return merged, true
}

func gitCommitIdentityArgs(ctx context.Context, cfg WorkspaceConfig, dir string) []string {
	if email, err := localGit(cfg).Output(ctx, dir, "config", "user.email"); err == nil && email != "" {
		return nil
	}
	return []string{"-c", "user.name=Baton Agent", "-c", "user.email=agent@baton.local"}
}

func sanitizeBranchSegment(raw, fallback string) string {
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !unicode.IsControl(r) && !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 30 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return fallback
	}
	return out
}

func shortUUIDSegment(id string) string {
	cleaned := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(id)), "-", "")
	if len(cleaned) >= 8 {
		return cleaned[:8]
	}
	if cleaned != "" {
		return cleaned
	}
	return "run"
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func isGitRepository(ctx context.Context, dir string) bool {
	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := localGit(WorkspaceConfig{}).Output(checkCtx, dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && out == "true"
}
