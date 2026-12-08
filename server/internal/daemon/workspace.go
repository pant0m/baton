package daemon

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

type WorkspaceConfig struct {
	sourceWaitTimeout              time.Duration
	DataDir, BrowseRoot, MachineID string
	AllowFileGitURLs               bool
}

type PreparationError struct {
	FailureKind string
	Message     string
}

func (e *PreparationError) Error() string { return e.FailureKind + ": " + e.Message }

func within(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

func PrepareWorkspace(ctx context.Context, cfg WorkspaceConfig, locks *DirLocks, bundle *protocol.RunExecutionBundle) (string, func(), error) {
	root, release, err := prepareWorkspace(ctx, cfg, locks, bundle)
	if err != nil {
		return "", nil, err
	}
	return filepath.Clean(root.Name()), release, nil
}

func prepareWorkspace(ctx context.Context, cfg WorkspaceConfig, locks *DirLocks, bundle *protocol.RunExecutionBundle) (*workspace, func(), error) {
	if bundle.Run.Scope == "chat" {
		var chatID uuid.UUID
		if bundle.Chat != nil && bundle.Chat.ID != uuid.Nil {
			chatID = bundle.Chat.ID
		} else if bundle.Run.ChatID != nil && *bundle.Run.ChatID != uuid.Nil {
			chatID = *bundle.Run.ChatID
		}
		if chatID == uuid.Nil {
			return nil, nil, &PreparationError{"invalid_chat", "chat run is missing a chat ID"}
		}
		return withStrategy("chat")(prepareChatWorkspace(ctx, cfg, locks, chatID))
	}
	issueID := bundle.Run.IssueID.String()
	var repo *protocol.ProjectResourceSnapshot
	var otherMachine bool
	if bundle.Project != nil {
		for _, res := range bundle.Project.Resources {
			switch res.Kind {
			case "local_directory":
				if res.MachineID != cfg.MachineID {
					otherMachine = true
					continue
				}
				return prepareLocalWorkspace(ctx, cfg, locks, res, bundle)
			case "repository":
				if repo == nil || res.Position < repo.Position ||
					(res.Position == repo.Position && res.ID.String() < repo.ID.String()) {
					repo = &res
				}
			}
		}
	}
	if otherMachine {
		return nil, nil, &PreparationError{"machine_mismatch", "local directory belongs to another machine"}
	}
	if repo == nil {
		path := filepath.Join(cfg.DataDir, "scratch", issueID)
		return withStrategy("scratch")(lockWorkspace(ctx, locks, path, "", func() error { return os.MkdirAll(path, 0700) }))
	}
	if !validGitURL(repo.URL, cfg.AllowFileGitURLs) || !validGitRef(repo.GitRef) {
		return nil, nil, &PreparationError{"invalid_repository", "repository URL or ref is not allowed"}
	}
	path := filepath.Join(cfg.DataDir, "worktrees", bundle.Project.ID.String(), issueID)
	mirror := filepath.Join(cfg.DataDir, "repos", fmt.Sprintf("%x.git", sha256.Sum256([]byte(repo.URL))))
	work, release, err := withStrategy("repo_worktree")(lockWorkspace(ctx, locks, path, mirror, func() error {
		return prepareWorktree(ctx, cfg, path, mirror, *repo, bundle)
	}))
	if err == nil && work != nil {
		work.resource = repo
		work.initialCommit, _ = workspaceGit(cfg).Output(ctx, path, "rev-parse", "--verify", "HEAD")
	}
	return work, release, err
}

// withStrategy labels a prepared workspace with how it was laid out.
func withStrategy(strategy string) func(*workspace, func(), error) (*workspace, func(), error) {
	return func(work *workspace, release func(), err error) (*workspace, func(), error) {
		if work != nil {
			work.strategy = strategy
		}
		return work, release, err
	}
}

type workspace struct {
	*os.Root
	browse        *os.Root
	rel           string
	intended      string
	localWorktree *localWorktreeSession
	resource      *protocol.ProjectResourceSnapshot
	initialCommit string
	// strategy is scratch, repo_worktree, local_in_place, local_worktree, docker_worktree, or chat.
	strategy string
}

func prepareChatWorkspace(ctx context.Context, cfg WorkspaceConfig, locks *DirLocks, chatID uuid.UUID) (*workspace, func(), error) {
	if cfg.DataDir == "" {
		return nil, nil, &PreparationError{"invalid_path", "daemon data directory is not configured"}
	}
	dataDir, err := canonicalPath(cfg.DataDir)
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, nil, err
	}
	dataDir, err = filepath.EvalSymlinks(dataDir)
	if err != nil {
		return nil, nil, err
	}
	intended := filepath.Join(dataDir, "chats", chatID.String())
	unlock, err := locks.acquire(ctx, intended)
	if err != nil {
		return nil, nil, err
	}
	dataRoot, err := os.OpenRoot(dataDir)
	if err != nil {
		unlock()
		return nil, nil, err
	}
	if err := ensureRealDir(dataRoot, "chats"); err != nil {
		dataRoot.Close()
		unlock()
		return nil, nil, err
	}
	chatsRoot, err := openDirectoryTree(dataRoot, "chats")
	if err != nil {
		dataRoot.Close()
		unlock()
		return nil, nil, &PreparationError{"invalid_path", "chat workspace root is unavailable or not a real directory"}
	}
	defer chatsRoot.Close()
	if err := ensureRealDir(chatsRoot, chatID.String()); err != nil {
		dataRoot.Close()
		unlock()
		return nil, nil, err
	}
	chatRoot, err := openDirectoryTree(chatsRoot, chatID.String())
	if err != nil {
		dataRoot.Close()
		unlock()
		return nil, nil, &PreparationError{"invalid_path", "chat workspace directory is unavailable or not a real directory"}
	}
	now := time.Now()
	_ = chatRoot.Chtimes(".", now, now)
	work := &workspace{
		Root:     chatRoot,
		browse:   dataRoot,
		rel:      path.Join("chats", chatID.String()),
		intended: intended,
	}
	release := func() { work.close(); unlock() }
	if err := work.verify(); err != nil {
		release()
		return nil, nil, err
	}
	return work, release, nil
}

func ensureRealDir(parent *os.Root, name string) error {
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		if err := parent.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = parent.Lstat(name)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return &PreparationError{"invalid_path", "workspace component is not a real directory"}
	}
	return nil
}

func openWorkspace(path string, unlock func()) (*workspace, func(), error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		unlock()
		return nil, nil, err
	}
	return &workspace{Root: root}, func() { root.Close(); unlock() }, nil
}

func lockWorkspace(ctx context.Context, locks *DirLocks, path, extra string, prepare func() error) (*workspace, func(), error) {
	// Managed paths keep the same key before and after preparation creates them.
	key, err := canonicalPath(path)
	if err != nil {
		return nil, nil, err
	}
	keys := []string{key}
	if extra != "" {
		extra, err = canonicalPath(extra)
		if err != nil {
			return nil, nil, err
		}
		keys = append(keys, extra)
	}
	held, err := locks.acquireMany(ctx, keys...)
	if err != nil {
		return nil, nil, err
	}
	if err := prepare(); err != nil {
		held.release()
		return nil, nil, err
	}
	if extra != "" && extra != key {
		held[extra]()
	}
	return openWorkspace(key, held[key])
}

func prepareLocalWorkspace(ctx context.Context, cfg WorkspaceConfig, locks *DirLocks, res protocol.ProjectResourceSnapshot, bundle *protocol.RunExecutionBundle) (*workspace, func(), error) {
	work, err := openLocalWorkspace(cfg, res.Path)
	if err != nil {
		return nil, nil, err
	}
	source := filepath.Clean(work.Name())
	info, err := work.Stat(".")
	if err != nil {
		work.close()
		return nil, nil, err
	}
	sourceKey := directoryIdentity(source, info)
	switch res.Mode {
	case "", "in_place":
		unlock, err := locks.acquire(ctx, sourceKey)
		if err != nil {
			work.close()
			return nil, nil, err
		}
		release := func() { work.close(); unlock() }
		if err := work.verify(); err != nil {
			release()
			return nil, nil, err
		}
		work.strategy = "local_in_place"
		resCopy := res
		work.resource = &resCopy
		work.initialCommit, _ = localGit(cfg).Output(ctx, source, "rev-parse", "--verify", "HEAD")
		return work, release, nil
	case "worktree", "docker_worktree":
		defer work.close()
		isContainer := res.Mode == "docker_worktree"
		session, err := prepareLocalWorktreeSession(ctx, cfg, locks, work, bundle, isContainer)
		if err != nil {
			return nil, nil, err
		}
		root, err := os.OpenRoot(session.workDir)
		if err != nil {
			session.discard(context.WithoutCancel(ctx))
			if session.releaseTaskLock != nil {
				session.releaseTaskLock()
			}
			return nil, nil, err
		}
		strategy := "local_worktree"
		if isContainer {
			strategy = "docker_worktree"
			session.container = true
		}
		resCopy := res
		wtWork := &workspace{Root: root, intended: filepath.Clean(session.workDir), localWorktree: session, resource: &resCopy, strategy: strategy}
		return wtWork, func() {
			root.Close()
			if session.releaseTaskLock != nil {
				session.releaseTaskLock()
			}
		}, nil
	default:
		work.close()
		return nil, nil, &PreparationError{"invalid_path", "unsupported local directory mode"}
	}
}

func openLocalWorkspace(cfg WorkspaceConfig, requested string) (*workspace, error) {
	invalid := &PreparationError{"invalid_path", "local directory is outside the browse root, unavailable, or changed"}
	base, err := filepath.EvalSymlinks(cfg.BrowseRoot)
	if err != nil {
		return nil, invalid
	}
	path, err := filepath.EvalSymlinks(requested)
	rel, contained := within(base, path)
	if err != nil || !filepath.IsAbs(path) || !contained {
		return nil, invalid
	}
	for _, subdir := range []string{"worktrees", "repos", "scratch", "run-skills", "run-plugins", "chats"} {
		managed, err := canonicalPath(filepath.Join(cfg.DataDir, subdir))
		if err != nil {
			return nil, err
		}
		if insideManagedDirectory(managed, path) {
			return nil, &PreparationError{"invalid_path", "local directory is inside daemon-managed storage"}
		}
	}
	browse, err := os.OpenRoot(base)
	if err != nil {
		return nil, invalid
	}
	root, err := openDirectoryTree(browse, rel)
	if err != nil {
		browse.Close()
		return nil, invalid
	}
	return &workspace{Root: root, browse: browse, rel: rel}, nil
}

func insideManagedDirectory(managed, path string) bool {
	if _, ok := within(managed, path); ok {
		return true
	}
	// Filesystem identity also catches aliases on case-insensitive filesystems.
	info, err := os.Stat(managed)
	if err != nil {
		return false
	}
	for {
		if current, err := os.Stat(path); err == nil && os.SameFile(info, current) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

func (w *workspace) close() {
	w.Root.Close()
	if w.browse != nil {
		w.browse.Close()
	}
}

func (w *workspace) verify() error {
	invalid := &PreparationError{"invalid_path", "workspace directory changed after preparation"}
	name := filepath.Clean(w.Name())
	if w.intended != "" && name != w.intended {
		return invalid
	}
	held, heldErr := w.Stat(".")
	current, currentErr := os.Stat(name)
	real, realErr := filepath.EvalSymlinks(name)
	if heldErr != nil || currentErr != nil || realErr != nil || real != name || !os.SameFile(held, current) {
		return invalid
	}
	if w.browse != nil {
		if err := checkDirs(w.browse, w.rel); err != nil {
			return invalid
		}
		relative, err := w.browse.Lstat(w.rel)
		if err != nil || relative.Mode()&os.ModeSymlink != 0 || !relative.IsDir() || !os.SameFile(held, relative) {
			return invalid
		}
	}
	return nil
}

// Keep these rules in step with the project resource API.
const repositoryHostLabel = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?`

var (
	repositoryUser   = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)
	repositoryHost   = regexp.MustCompile(`^` + repositoryHostLabel + `(?:\.` + repositoryHostLabel + `)*$`)
	repositoryPath   = regexp.MustCompile(`^[A-Za-z0-9._~+/-]*$`)
	repositoryGitRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

func validGitURL(raw string, allowFile bool) bool {
	if allowFile && strings.HasPrefix(raw, "file://") {
		u, err := url.Parse(raw)
		return err == nil && u.Host == "" && u.User == nil && filepath.IsAbs(u.Path) &&
			!u.ForceQuery && u.RawQuery == "" && u.Fragment == ""
	}
	if len(raw) > 2000 || strings.Contains(raw, "%") {
		return false
	}
	scheme, rest, hasScheme := strings.Cut(raw, "://")
	if !hasScheme || (scheme != "http" && scheme != "https" && scheme != "ssh") {
		authority, path, _ := strings.Cut(raw, ":")
		user, host, _ := strings.Cut(authority, "@")
		return repositoryUser.MatchString(user) && validRepositoryHostname(host) && path != "" && validRepositoryPath(path)
	}
	authority, path, hasPath := strings.Cut(rest, "/")
	if hasPath {
		path = "/" + path
	}
	user, hostPort, hasUser := strings.Cut(authority, "@")
	if hasUser {
		if scheme != "ssh" || !repositoryUser.MatchString(user) {
			return false
		}
	} else {
		user, hostPort = "", authority
	}
	host, ok := repositoryURLHost(hostPort)
	if !ok || !validRepositoryPath(path) {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Host == hostPort && parsed.Hostname() == host &&
		parsed.User.Username() == user && parsed.Path == path
}

func validRepositoryHostname(host string) bool {
	return len(host) <= 253 && repositoryHost.MatchString(host)
}

func repositoryURLHost(authority string) (string, bool) {
	host, port, hasPort := strings.Cut(authority, ":")
	if strings.HasPrefix(authority, "[") {
		var suffix string
		var closed bool
		host, suffix, closed = strings.Cut(authority[1:], "]")
		addr, err := netip.ParseAddr(host)
		if !closed || err != nil || !addr.Is6() || addr.Zone() != "" {
			return "", false
		}
		port, hasPort = strings.CutPrefix(suffix, ":")
		if suffix != "" && !hasPort {
			return "", false
		}
	} else if !validRepositoryHostname(host) {
		return "", false
	}
	if hasPort {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 || strings.HasPrefix(port, "+") {
			return "", false
		}
	}
	return host, true
}

func validRepositoryPath(path string) bool {
	if !repositoryPath.MatchString(path) {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "." || part == ".." || strings.HasPrefix(part, "-") {
			return false
		}
	}
	return true
}

func validGitRef(ref string) bool {
	if ref == "" {
		return true
	}
	if len(ref) > 200 || !repositoryGitRef.MatchString(ref) || strings.Contains(ref, "..") ||
		strings.Contains(ref, "//") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".lock") {
		return false
	}
	for part := range strings.SplitSeq(ref, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

func prepareWorktree(ctx context.Context, cfg WorkspaceConfig, path, mirror string, repo protocol.ProjectResourceSnapshot, bundle *protocol.RunExecutionBundle) error {
	runGit := func(args ...string) (string, error) { return workspaceGit(cfg).Output(ctx, "", args...) }

	ref := repo.GitRef
	if ref == "" {
		ref = "HEAD"
	}
	if exists, err := reusedWorktree(runGit, path, mirror, ref); exists || err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// Resolve insteadOf using the same configuration as this transport.
	resolveDir := ""
	if _, err := os.Stat(mirror); err == nil {
		resolveDir = mirror
	}
	fetchURL, err := workspaceGit(cfg).Output(ctx, resolveDir, "ls-remote", "--get-url", "--", repo.URL)
	if err != nil {
		return err
	}
	info := parseRemoteRepoInfo(fetchURL, bundle)
	remoteGit := workspaceGit(cfg).withRemoteAuth(fetchURL, info).Env("LC_ALL=C")
	remoteError := func(err error) error {
		message := strings.ToLower(err.Error())
		if info.Provider != "" && (strings.HasPrefix(repo.URL, "https://") || strings.HasPrefix(repo.URL, "http://")) &&
			(strings.Contains(message, "authentication failed") || strings.Contains(message, "terminal prompts disabled") ||
				strings.Contains(message, "returned error: 401") || strings.Contains(message, "returned error: 403") || strings.Contains(message, "repository not found")) {
			detail := "repository access requires a token with read permission in the agent environment"
			if remoteGit.authHint != "" {
				detail += "; " + remoteGit.authHint
			}
			return &PreparationError{"repository_auth_required", detail}
		}
		return err
	}
	if _, err := os.Stat(mirror); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(mirror), 0700); err != nil {
			return err
		}
		temp, err := os.MkdirTemp(filepath.Dir(mirror), ".clone-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temp)
		if _, err := remoteGit.Output(ctx, "", "clone", "--mirror", "--", repo.URL, temp); err != nil {
			return remoteError(err)
		}
		if err := os.Rename(temp, mirror); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if _, err := remoteGit.Output(ctx, "", "-C", mirror, "fetch", "--prune", "--", repo.URL, "+refs/*:refs/*"); err != nil {
		return remoteError(err)
	}
	checkoutURL, err := workspaceGit(cfg).Output(ctx, mirror, "remote", "get-url", "origin")
	if err != nil {
		return err
	}
	checkout := workspaceGit(cfg).withRemoteAuth(checkoutURL, parseRemoteRepoInfo(checkoutURL, bundle))
	err = addWorktree(func(args ...string) (string, error) { return checkout.Output(ctx, "", args...) }, path, mirror, ref)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "lfs") {
		return &PreparationError{"repository_lfs_failed", fmt.Sprintf("LFS checkout failed; repository credentials are scoped to the HTTPS repository URL: %v", err)}
	}
	return err
}

func gitPreparationError(err error, kind, detail string) error {
	var preparation *PreparationError
	if errors.As(err, &preparation) {
		return err
	}
	return &PreparationError{kind, detail}
}

func reusedWorktree(runGit func(...string) (string, error), path, repository, ref string) (bool, error) {
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	var originalRef string
	if err := readJSONFile(path+".json", &originalRef); err != nil || originalRef != ref {
		return false, &PreparationError{"incompatible_worktree", "existing issue worktree uses a different or unknown repository ref"}
	}
	common, gitErr := runGit("-C", path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	top, topErr := runGit("-C", path, "rev-parse", "--show-toplevel")
	realRepo, repoErr := canonicalPath(repository)
	realPath, pathErr := canonicalPath(path)
	if gitErr == nil && topErr == nil && repoErr == nil && pathErr == nil && common == realRepo && top == realPath {
		return true, nil
	}
	return false, &PreparationError{"incompatible_worktree", "existing issue directory is not a worktree of the selected repository"}
}

func addWorktree(runGit func(...string) (string, error), path, repository, ref string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	commit, err := runGit("-C", repository, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return gitPreparationError(err, "invalid_ref", "repository ref does not identify a commit")
	}
	if err := writeJSONAtomic(path+".json", ref); err != nil {
		return err
	}
	_, err = runGit("-C", repository, "worktree", "add", "--detach", "--", path, commit)
	return err
}

const staleChatWorkdirTTL = 7 * 24 * time.Hour

// sweepStaleChatWorkdirs removes inactive <dataDir>/chats/<uuid> directories older than 7 days.
// Errors are skipped cleanly and deletions are strictly confined to canonical UUID entries
// relative to a pinned handle on <dataDir>/chats.
func sweepStaleChatWorkdirs(dataDir string, now time.Time) {
	if dataDir == "" {
		return
	}
	dataRoot, err := os.OpenRoot(dataDir)
	if err != nil {
		return
	}
	defer dataRoot.Close()
	chatsRoot, err := openDirectoryTree(dataRoot, "chats")
	if err != nil {
		return
	}
	defer chatsRoot.Close()
	sweepChatsRoot(chatsRoot, now)
}

func sweepChatsRoot(chatsRoot *os.Root, now time.Time) {
	entries, err := fs.ReadDir(chatsRoot.FS(), ".")
	if err != nil {
		return
	}
	cutoff := now.Add(-staleChatWorkdirTTL)
	for _, entry := range entries {
		name := entry.Name()
		id, err := uuid.Parse(name)
		if err != nil || id == uuid.Nil || id.String() != name {
			continue
		}
		entryInfo, err := chatsRoot.Lstat(name)
		if err != nil || entryInfo.Mode()&os.ModeSymlink != 0 || !entryInfo.IsDir() {
			continue
		}
		if entryInfo.ModTime().Before(cutoff) {
			_ = chatsRoot.RemoveAll(name)
		}
	}
}
