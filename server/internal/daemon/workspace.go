package daemon

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"baton/server/pkg/protocol"
)

type WorkspaceConfig struct {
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

func prepareWorkspace(ctx context.Context, cfg WorkspaceConfig, locks *DirLocks, bundle *protocol.RunExecutionBundle) (*os.Root, func(), error) {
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
				root, release, err := lockLocalWorkspace(ctx, cfg.BrowseRoot, res.Path, locks)
				if err != nil {
					return nil, nil, err
				}
				switch res.Mode {
				case "", "in_place":
					return root, release, nil
				case "worktree":
					defer release()
					path := filepath.Join(cfg.DataDir, "worktrees", bundle.Project.ID.String(), issueID)
					if canonical, err := canonicalPath(path); err != nil || canonical == filepath.Clean(root.Name()) {
						return nil, nil, &PreparationError{"invalid_path", "local checkout overlaps its managed worktree"}
					}
					return lockWorkspace(ctx, locks, path, func() error {
						if err := verifyWorkspace(root); err != nil {
							return err
						}
						return prepareLocalWorktree(ctx, cfg, root.Name(), path)
					})
				default:
					release()
					return nil, nil, &PreparationError{"invalid_path", "unsupported local directory mode"}
				}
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
		return lockWorkspace(ctx, locks, path, func() error { return os.MkdirAll(path, 0700) })
	}
	if !validGitURL(repo.URL, cfg.AllowFileGitURLs) || !validGitRef(repo.GitRef) {
		return nil, nil, &PreparationError{"invalid_repository", "repository URL or ref is not allowed"}
	}
	path := filepath.Join(cfg.DataDir, "worktrees", bundle.Project.ID.String(), issueID)
	return lockWorkspace(ctx, locks, path, func() error {
		return prepareWorktree(ctx, cfg, locks, path, *repo)
	})
}

func lockWorkspace(ctx context.Context, locks *DirLocks, path string, prepare func() error) (*os.Root, func(), error) {
	release, err := locks.Acquire(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	if err := prepare(); err != nil {
		release()
		return nil, nil, err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		release()
		return nil, nil, err
	}
	root, err := os.OpenRoot(realPath)
	if err != nil {
		release()
		return nil, nil, err
	}
	return root, func() { root.Close(); release() }, nil
}

func lockLocalWorkspace(ctx context.Context, base, requested string, locks *DirLocks) (*os.Root, func(), error) {
	invalid := &PreparationError{"invalid_path", "local directory is outside the browse root, unavailable, or changed"}
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil, nil, invalid
	}
	browse, err := os.OpenRoot(base)
	if err != nil {
		return nil, nil, invalid
	}
	defer browse.Close()
	path, err := filepath.EvalSymlinks(requested)
	rel, contained := within(base, path)
	if err != nil || !filepath.IsAbs(path) || !contained {
		return nil, nil, invalid
	}
	before, err := browse.Stat(rel)
	if err != nil || !before.IsDir() {
		return nil, nil, invalid
	}
	release, err := locks.acquire(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	root, err := browse.OpenRoot(rel)
	if err == nil {
		after, statErr := root.Stat(".")
		current, realErr := filepath.EvalSymlinks(path)
		if statErr == nil && os.SameFile(before, after) && realErr == nil && current == path && verifyWorkspace(root) == nil {
			return root, func() { root.Close(); release() }, nil
		}
		root.Close()
	}
	release()
	return nil, nil, invalid
}

func verifyWorkspace(root *os.Root) error {
	held, heldErr := root.Stat(".")
	current, currentErr := os.Stat(root.Name())
	real, realErr := filepath.EvalSymlinks(root.Name())
	if heldErr != nil || currentErr != nil || realErr != nil || real != filepath.Clean(root.Name()) || !os.SameFile(held, current) {
		return &PreparationError{"invalid_path", "workspace directory changed after preparation"}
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

func prepareWorktree(ctx context.Context, cfg WorkspaceConfig, locks *DirLocks, path string, repo protocol.ProjectResourceSnapshot) error {
	mirror := filepath.Join(cfg.DataDir, "repos", fmt.Sprintf("%x.git", sha256.Sum256([]byte(repo.URL))))
	unlock, err := locks.Acquire(ctx, mirror)
	if err != nil {
		return err
	}
	defer unlock()

	ref := repo.GitRef
	if ref == "" {
		ref = "HEAD"
	}
	if exists, err := reusedWorktree(ctx, cfg, path, mirror, ref); exists || err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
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
		if _, err := git(ctx, cfg, "clone", "--mirror", "--", repo.URL, temp); err != nil {
			return err
		}
		if err := os.Rename(temp, mirror); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if _, err := git(ctx, cfg, "-C", mirror, "fetch", "--prune", "--", repo.URL, "+refs/*:refs/*"); err != nil {
		return err
	}
	return addWorktree(ctx, cfg, path, mirror, ref)
}

func prepareLocalWorktree(ctx context.Context, cfg WorkspaceConfig, source, path string) error {
	top, err := git(ctx, cfg, "-C", source, "rev-parse", "--show-toplevel")
	common, commonErr := git(ctx, cfg, "-C", source, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || commonErr != nil || top != filepath.Clean(source) {
		return &PreparationError{"invalid_repository", "local worktree mode requires the root of a Git checkout"}
	}
	if exists, err := reusedWorktree(ctx, cfg, path, common, "HEAD"); exists || err != nil {
		return err
	}
	return addWorktree(ctx, cfg, path, source, "HEAD")
}

func reusedWorktree(ctx context.Context, cfg WorkspaceConfig, path, repository, ref string) (bool, error) {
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
	common, gitErr := git(ctx, cfg, "-C", path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	top, topErr := git(ctx, cfg, "-C", path, "rev-parse", "--show-toplevel")
	realRepo, repoErr := canonicalPath(repository)
	realPath, pathErr := canonicalPath(path)
	if gitErr == nil && topErr == nil && repoErr == nil && pathErr == nil && common == realRepo && top == realPath {
		return true, nil
	}
	return false, &PreparationError{"incompatible_worktree", "existing issue directory is not a worktree of the selected repository"}
}

func addWorktree(ctx context.Context, cfg WorkspaceConfig, path, repository, ref string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	commit, err := git(ctx, cfg, "-C", repository, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return &PreparationError{"invalid_ref", "repository ref does not identify a commit"}
	}
	if err := writeJSONAtomic(path+".json", ref); err != nil {
		return err
	}
	_, err = git(ctx, cfg, "-C", repository, "worktree", "add", "--detach", "--", path, commit)
	return err
}

func git(ctx context.Context, cfg WorkspaceConfig, args ...string) (string, error) {
	if !cfg.AllowFileGitURLs {
		args = append([]string{"-c", "protocol.file.allow=never"}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git command failed: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}
