package daemon

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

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
				root, rootErr := filepath.EvalSymlinks(cfg.BrowseRoot)
				path, err := filepath.EvalSymlinks(res.Path)
				if _, ok := within(root, path); !ok || err != nil || rootErr != nil || !filepath.IsAbs(path) {
					return "", nil, &PreparationError{"invalid_path", "local directory is outside the browse root or unavailable"}
				}
				info, err := os.Stat(path)
				if err != nil || !info.IsDir() {
					return "", nil, &PreparationError{"invalid_path", "local workspace must be a directory"}
				}
				release, err := locks.Acquire(ctx, path)
				return path, release, err
			case "repository":
				if repo == nil || res.Position < repo.Position ||
					(res.Position == repo.Position && res.ID.String() < repo.ID.String()) {
					repo = &res
				}
			}
		}
	}
	if otherMachine {
		return "", nil, &PreparationError{"machine_mismatch", "local directory belongs to another machine"}
	}
	if repo == nil {
		path := filepath.Join(cfg.DataDir, "scratch", issueID)
		release, err := locks.Acquire(ctx, path)
		if err != nil {
			return "", nil, err
		}
		if err := os.MkdirAll(path, 0700); err != nil {
			release()
			return "", nil, err
		}
		return path, release, nil
	}
	if !validGitURL(repo.URL, cfg.AllowFileGitURLs) || !validGitRef(repo.GitRef) {
		return "", nil, &PreparationError{"invalid_repository", "repository URL or ref is not allowed"}
	}
	path := filepath.Join(cfg.DataDir, "worktrees", bundle.Project.ID.String(), issueID)
	release, err := locks.Acquire(ctx, path)
	if err != nil {
		return "", nil, err
	}
	if err := prepareWorktree(ctx, cfg, locks, path, *repo); err != nil {
		release()
		return "", nil, err
	}
	return path, release, nil
}

var scpGitURL = regexp.MustCompile(`^git@[a-zA-Z0-9.-]+:[^:]+$`)

func validGitURL(raw string, allowFile bool) bool {
	if raw == "" || strings.HasPrefix(raw, "-") || strings.Contains(raw, "::") ||
		strings.ContainsRune(raw, '\\') || strings.ContainsFunc(raw, invalidGitRune) {
		return false
	}
	if scpGitURL.MatchString(raw) {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case "https", "http", "ssh":
		return u.Hostname() != "" && !strings.HasPrefix(u.Hostname(), "-")
	case "file":
		return allowFile && u.Host == "" && filepath.IsAbs(u.Path)
	default:
		return false
	}
}

func invalidGitRune(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

func validGitRef(ref string) bool {
	return !strings.HasPrefix(ref, "-") && !strings.Contains(ref, "..") &&
		!strings.ContainsAny(ref, "~^:?*[\\") && !strings.ContainsFunc(ref, invalidGitRune)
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
	refPath := path + ".json"
	if _, err := os.Lstat(path); err == nil {
		var originalRef string
		if err := readJSONFile(refPath, &originalRef); err != nil || originalRef != ref {
			return &PreparationError{"incompatible_worktree", "existing issue worktree uses a different or unknown repository ref"}
		}
		common, gitErr := git(ctx, cfg, "-C", path, "rev-parse", "--path-format=absolute", "--git-common-dir")
		top, topErr := git(ctx, cfg, "-C", path, "rev-parse", "--show-toplevel")
		realMirror, mirrorErr := canonicalPath(mirror)
		realPath, pathErr := canonicalPath(path)
		if gitErr == nil && topErr == nil && mirrorErr == nil && pathErr == nil && common == realMirror && top == realPath {
			return nil
		}
		return &PreparationError{"incompatible_worktree", "existing issue directory is not a worktree of the selected repository"}
	} else if !errors.Is(err, os.ErrNotExist) {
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
	commit, err := git(ctx, cfg, "-C", mirror, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return &PreparationError{"invalid_ref", "repository ref does not identify a commit"}
	}
	if err := writeJSONAtomic(refPath, ref); err != nil {
		return err
	}
	_, err = git(ctx, cfg, "-C", mirror, "worktree", "add", "--detach", "--", path, commit)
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
