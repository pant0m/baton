package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const (
	FailureCodeShipSecretDetected = "ship_secret_detected"

	batonCoAuthoredByTrailer = "Co-authored-by: Baton Agent <agent@baton.local>"

	shipHTTPTimeout     = 30 * time.Second
	maxShipPRBodyBytes  = 16 << 10
	defaultGitHubAPIURL = "https://api.github.com"
	defaultGitLabAPIURL = "https://gitlab.com/api/v4"
)

// appendCoAuthoredByTrailer appends the Baton Co-authored-by git trailer cleanly
// and idempotently when not already present in message.
func appendCoAuthoredByTrailer(message string) string {
	trimmed := strings.TrimRight(message, "\r\n")
	for line := range strings.SplitSeq(trimmed, "\n") {
		if strings.EqualFold(strings.TrimSpace(line), batonCoAuthoredByTrailer) {
			return trimmed
		}
	}
	if trimmed == "" {
		return batonCoAuthoredByTrailer
	}
	return trimmed + "\n\n" + batonCoAuthoredByTrailer
}

func formatRunCommitMessage(base string, addCoAuthoredBy bool) string {
	if !addCoAuthoredBy {
		return base
	}
	return appendCoAuthoredByTrailer(base)
}

type secretPattern struct {
	name string
	re   *regexp.Regexp
}

var highConfidenceSecretPatterns = []secretPattern{
	{name: "openai_or_anthropic_key", re: regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`)},
	{name: "github_token", re: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{30,})\b`)},
	{name: "aws_access_key", re: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{name: "slack_token", re: regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{20,}\b`)},
	{name: "pem_private_key", re: regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA |[A-Z ]*)?PRIVATE KEY-----`)},
	{name: "baton_token", re: regexp.MustCompile(`\bbat_(?:run_|whk_|setup_)?[A-Za-z0-9_-]{20,}\b`)},
}

var rawCommitSHAPattern = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

func isExcludedSecretScanPath(relPath string) bool {
	clean := strings.TrimPrefix(filepath.ToSlash(relPath), "/")
	if clean == "" {
		return false
	}
	if strings.HasPrefix(clean, "vendor/") || strings.Contains(clean, "/vendor/") ||
		strings.HasPrefix(clean, "node_modules/") || strings.Contains(clean, "/node_modules/") {
		return true
	}
	switch path.Base(clean) {
	case "pnpm-lock.yaml", "package-lock.json", "yarn.lock", "go.sum", "Cargo.lock", "composer.lock", "Gemfile.lock", "poetry.lock", "uv.lock":
		return true
	default:
		return false
	}
}

// ScanDiffForSecrets scans unified diff text for high-confidence leaked
// credentials in added lines (+), never returning the raw secret values.
func ScanDiffForSecrets(diff string) []string {
	var findings []string
	seen := make(map[string]bool)
	currentFile := ""

	for line := range strings.SplitSeq(diff, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if after, ok := strings.CutPrefix(line, "+++ "); ok {
			target := strings.TrimSpace(after)
			if target == "/dev/null" {
				currentFile = ""
			} else {
				currentFile = strings.TrimPrefix(target, "b/")
			}
			continue
		}
		if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
			continue
		}
		if isExcludedSecretScanPath(currentFile) {
			continue
		}
		added := line[1:]
		for _, p := range highConfidenceSecretPatterns {
			if p.re.MatchString(added) {
				label := p.name
				if currentFile != "" {
					label = fmt.Sprintf("%s (%s)", p.name, currentFile)
				}
				if !seen[label] {
					seen[label] = true
					findings = append(findings, label)
				}
			}
		}
	}
	slices.Sort(findings)
	return findings
}

var diffHunkHeaderPattern = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

// ScanUploadedDiffForSecrets scans EVERY hunk content line (+, -, and context)
// of a unified diff patch using proper hunk line accounting so credentials
// removed during cleanup or on lines starting with '--- '/'+++ '/'@@ ' inside
// a hunk cannot bypass detection and survive in uploaded review patches.
func ScanUploadedDiffForSecrets(diff string) []string {
	var findings []string
	seen := make(map[string]bool)
	currentFile := ""
	inHunk := false
	oldRem := 0
	newRem := 0

	for line := range strings.SplitSeq(diff, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if !inHunk {
			if strings.HasPrefix(line, "diff --git ") {
				currentFile = ""
				continue
			}
			if after, ok := strings.CutPrefix(line, "+++ "); ok {
				target := strings.TrimSpace(after)
				if target == "/dev/null" {
					currentFile = ""
				} else {
					currentFile = strings.TrimPrefix(target, "b/")
				}
				continue
			}
			if m := diffHunkHeaderPattern.FindStringSubmatch(line); m != nil {
				oldRem = 1
				if m[1] != "" {
					oldRem, _ = strconv.Atoi(m[1])
				}
				newRem = 1
				if m[2] != "" {
					newRem, _ = strconv.Atoi(m[2])
				}
				inHunk = oldRem > 0 || newRem > 0
			}
			continue
		}

		if len(line) == 0 {
			continue
		}
		if strings.HasPrefix(line, `\ `) {
			continue
		}
		content := line
		switch line[0] {
		case '+':
			content = line[1:]
			newRem--
		case '-':
			content = line[1:]
			oldRem--
		case ' ':
			content = line[1:]
			oldRem--
			newRem--
		default:
			// Malformed or truncated hunk boundary; treat as non-hunk header and resync.
			inHunk = false
			if strings.HasPrefix(line, "diff --git ") {
				currentFile = ""
			}
			continue
		}
		if oldRem <= 0 && newRem <= 0 {
			inHunk = false
		}
		for _, p := range highConfidenceSecretPatterns {
			if p.re.MatchString(content) {
				label := p.name
				if currentFile != "" {
					label = fmt.Sprintf("%s (%s)", p.name, currentFile)
				}
				if !seen[label] {
					seen[label] = true
					findings = append(findings, label)
				}
			}
		}
	}
	return findings
}

func scanGitDiffForSecrets(ctx context.Context, runner gitRunner, repoDir, baseCommit, branch string) ([]string, error) {
	diff, err := runner.Output(
		ctx,
		repoDir,
		"diff",
		"--no-color",
		"--no-ext-diff",
		baseCommit+"..refs/heads/"+branch,
		"--",
		".",
		":(exclude)vendor/**",
		":(exclude)**/pnpm-lock.yaml",
		":(exclude)**/package-lock.json",
		":(exclude)**/yarn.lock",
		":(exclude)**/go.sum",
		":(exclude)**/Cargo.lock",
	)
	if err != nil {
		return nil, err
	}
	return ScanDiffForSecrets(diff), nil
}

func shipScanBase(ctx context.Context, runner gitRunner, repoDir, branch string, res protocol.ProjectResourceSnapshot) (string, error) {
	refs := []string{"refs/remotes/origin/HEAD"}
	if res.BaseBranch != "" {
		refs = append([]string{"refs/remotes/origin/" + res.BaseBranch, "refs/heads/" + res.BaseBranch}, refs...)
	}
	for _, ref := range refs {
		base, err := runner.Output(ctx, repoDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err == nil {
			return runner.Output(ctx, repoDir, "merge-base", branch, base)
		}
	}
	return "", errors.New("could not resolve the target branch for secret scanning")
}

func scanTaskHistory(ctx context.Context, runner gitRunner, repoDir, tip, pushURL string, res protocol.ProjectResourceSnapshot) ([]string, error) {
	base, err := shipScanBase(ctx, runner, repoDir, tip, res)
	if err != nil {
		return nil, err
	}
	revisions := tip
	// A local base or stale tracking ref may itself contain unpublished commits.
	// Exclude it only when the remote confirms it is already reachable there.
	target := "HEAD"
	if res.BaseBranch != "" {
		target = "refs/heads/" + res.BaseBranch
	}
	if advertised, err := runner.Output(ctx, repoDir, "ls-remote", "--", pushURL, target); err == nil {
		fields := strings.Fields(advertised)
		if len(fields) == 2 && rawCommitSHAPattern.MatchString(fields[0]) {
			if _, err := runner.Output(ctx, repoDir, "merge-base", "--is-ancestor", base, fields[0]); err == nil {
				revisions = base + ".." + tip
			}
		}
	}
	commits, err := runner.Output(ctx, repoDir, "rev-list", revisions)
	if err != nil {
		return nil, err
	}
	for commit := range strings.FieldsSeq(commits) {
		diff, err := runner.Output(ctx, repoDir, "show", "--format=", "--root", "--diff-merges=first-parent", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--text", "--unified=0", "--output-indicator-new=>", commit)
		if err != nil {
			return nil, err
		}
		// Preserve file headers while distinguishing added lines beginning with "++".
		diff = strings.ReplaceAll(diff, "\n>", "\n+ ")
		if findings := ScanDiffForSecrets(diff); len(findings) > 0 {
			return findings, nil
		}
	}
	return nil, nil
}

type remoteRepoInfo struct {
	Provider string // "github" or "gitlab"
	Host     string // HTTPS authority of the Git repository
	APIBase  string
	Owner    string
	Repo     string
	Token    string
}

func lookupShipEnv(bundle *protocol.RunExecutionBundle, keys ...string) string {
	for _, key := range keys {
		if bundle != nil && bundle.Agent.EnvVars != nil {
			if v := strings.TrimSpace(bundle.Agent.EnvVars[key]); v != "" {
				return v
			}
		}
	}
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

func parseRemoteRepoInfo(remoteURL string, bundle *protocol.RunExecutionBundle) remoteRepoInfo {
	ghAPI := strings.TrimRight(lookupShipEnv(bundle, "GITHUB_API_URL"), "/")
	glAPI := strings.TrimRight(lookupShipEnv(bundle, "GITLAB_API_URL"), "/")

	host, slug := splitGitRemoteHostAndSlug(remoteURL)
	if u, err := url.Parse(remoteURL); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
		host = u.Host
	}
	host = strings.TrimSuffix(strings.ToLower(host), ":443")
	if host == "" || !validRepositoryPath(slug) {
		return remoteRepoInfo{}
	}
	var provider, apiBase string
	switch strings.ToLower(host) {
	case "github.com":
		provider, apiBase = "github", ghAPI
		if apiBase == "" {
			apiBase = defaultGitHubAPIURL
		}
	case "gitlab.com":
		provider, apiBase = "gitlab", glAPI
		if apiBase == "" {
			apiBase = defaultGitLabAPIURL
		}
	default:
		switch {
		case validAPIOrigin("github", host, ghAPI):
			provider, apiBase = "github", ghAPI
		case validAPIOrigin("gitlab", host, glAPI):
			provider, apiBase = "gitlab", glAPI
		}
	}
	if !validAPIOrigin(provider, host, apiBase) {
		return remoteRepoInfo{}
	}

	var owner, repo string
	if provider == "gitlab" {
		idx := strings.LastIndex(slug, "/")
		if idx <= 0 || idx == len(slug)-1 {
			return remoteRepoInfo{}
		}
		owner, repo = slug[:idx], slug[idx+1:]
	} else {
		parts := strings.Split(strings.Trim(slug, "/"), "/")
		if len(parts) != 2 {
			return remoteRepoInfo{}
		}
		owner, repo = parts[len(parts)-2], parts[len(parts)-1]
	}
	if owner == "" || repo == "" {
		return remoteRepoInfo{}
	}

	var token string
	if provider == "gitlab" {
		token = lookupShipEnv(bundle, "GITLAB_TOKEN")
	} else {
		token = lookupShipEnv(bundle, "GITHUB_TOKEN", "GH_TOKEN")
	}
	return remoteRepoInfo{
		Provider: provider,
		APIBase:  apiBase, Host: host,
		Owner: owner,
		Repo:  repo,
		Token: token,
	}
}

func validAPIOrigin(provider, host, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || host == "" || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ":443")
	authority := strings.TrimSuffix(strings.ToLower(u.Host), ":443")
	switch host {
	case "github.com":
		return provider == "github" && authority == "api.github.com"
	case "gitlab.com":
		return provider == "gitlab" && authority == "gitlab.com"
	}
	if strings.HasPrefix(host, "github.com:") || strings.HasPrefix(host, "gitlab.com:") {
		return false
	}
	return (provider == "github" || provider == "gitlab") && authority == host
}

func (info remoteRepoInfo) checkedPR(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "https" && strings.EqualFold(strings.TrimSuffix(u.Host, ":443"), strings.TrimSuffix(info.Host, ":443")) && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.RawPath == "" {
		kind := "/pull/"
		if info.Provider == "gitlab" {
			kind = "/-/merge_requests/"
		}
		n, ok := strings.CutPrefix(u.Path, "/"+info.Owner+"/"+info.Repo+kind)
		if number, err := strconv.ParseInt(n, 10, 32); ok && err == nil && number > 0 && strconv.FormatInt(number, 10) == n && agent.NewRedactor(info.Token).RedactString(raw) == raw {
			return raw, nil
		}
	}
	return "", errors.New("hosting API returned an invalid pull request URL for this repository")
}

func splitGitRemoteHostAndSlug(raw string) (host, slug string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	trimGit := func(p string) string {
		p = strings.Trim(filepath.ToSlash(p), "/")
		return strings.TrimSuffix(p, ".git")
	}
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			return u.Hostname(), trimGit(u.Path)
		}
	}
	// SCP-like syntax: git@github.com:owner/repo.git
	if !strings.HasPrefix(raw, "/") && strings.Contains(raw, ":") {
		authority, rest, ok := strings.Cut(raw, ":")
		if ok && !strings.Contains(authority, "/") {
			_, h, hasAt := strings.Cut(authority, "@")
			if !hasAt {
				h = authority
			}
			return h, trimGit(rest)
		}
	}
	// Local filesystem path (e.g. /tmp/.../owner/repo.git in tests with custom GITHUB_API_URL).
	return "", trimGit(raw)
}

func defaultShipBranchName(bundle *protocol.RunExecutionBundle) string {
	issueSeg := "task"
	if bundle != nil {
		if bundle.Issue.Identifier != "" {
			issueSeg = sanitizeBranchSegment(bundle.Issue.Identifier, "task")
		} else if bundle.Run.IssueID.String() != "00000000-0000-0000-0000-000000000000" {
			issueSeg = shortUUIDSegment(bundle.Run.IssueID.String())
		}
	}
	return "baton/" + issueSeg
}

type ShipOptions struct {
	AllowFileGitURLs bool
	HTTPClient       *http.Client
	Log              func(error)
	Redact           func(string) string
}

func shipCompletedRun(ctx context.Context, locks *DirLocks, work *workspace, bundle *protocol.RunExecutionBundle, out *runExecutionOutcome, opts ShipOptions) {
	if work == nil || out == nil || out.Outcome != "completed" {
		return
	}
	if bundle != nil && bundle.Run.Scope == "chat" {
		return
	}
	res := work.resource
	if res == nil || !res.AutoPR {
		return
	}

	redact := opts.Redact
	if redact == nil {
		redact = func(s string) string { return s }
	}
	logWarn := func(err error) {
		if err != nil {
			out.Outcome = "failed"
			out.FailureKind = agent.FailurePermanent
			if out.FailureCode == "" {
				out.FailureCode = "ship_failed"
			}
			out.FailureMessage = redact(err.Error())
			if opts.Log != nil {
				opts.Log(errors.New(out.FailureMessage))
			}
		}
	}

	runner := localGit(WorkspaceConfig{AllowFileGitURLs: opts.AllowFileGitURLs})
	var repoDir, baseCommit, branch string
	var lockKey string
	if work.localWorktree != nil {
		if work.localWorktree.readOnly || (work.localWorktree.integration && work.localWorktree.parentStarted) {
			return
		}
		repoDir = work.localWorktree.gitRoot
		baseCommit = work.localWorktree.baseCommit
		branch = out.BranchName
		lockKey = work.localWorktree.gitRootLockKey
	} else {
		repoDir = work.Name()
		baseCommit = work.initialCommit
		branch = out.BranchName
		if branch == "" && repoDir != "" && baseCommit != "" {
			if work.strategy == "repo_worktree" {
				if dirty, dirtyErr := isWorktreeDirty(ctx, WorkspaceConfig{AllowFileGitURLs: opts.AllowFileGitURLs}, repoDir); dirtyErr == nil && dirty {
					msg := formatRunCommitMessage("chore(baton): uncommitted changes from run", bundle != nil && bundle.AddCoAuthoredBy)
					if _, commitErr := commitWorktreeAll(ctx, WorkspaceConfig{AllowFileGitURLs: opts.AllowFileGitURLs}, repoDir, msg); commitErr != nil {
						logWarn(fmt.Errorf("baton ship commit worktree changes failed: %w", commitErr))
						return
					}
				}
			}
			tip, err := runner.Output(ctx, repoDir, "rev-parse", "--verify", "HEAD")
			if err == nil && tip != "" && tip != baseCommit {
				sym, _ := runner.Output(ctx, repoDir, "symbolic-ref", "--quiet", "--short", "HEAD")
				if sym == "" && work.strategy == "repo_worktree" {
					sym = defaultShipBranchName(bundle)
					_, _ = runner.Combined(ctx, repoDir, "branch", "-f", sym, tip)
				}
				branch = sym
				out.BranchName = branch
			}
		}
	}
	if repoDir == "" || baseCommit == "" || branch == "" {
		return
	}

	shipCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), localWorktreeGitTimeout)
	defer cancel()

	if locks != nil && lockKey != "" {
		unlock, err := locks.acquire(shipCtx, lockKey)
		if err != nil {
			logWarn(fmt.Errorf("baton ship lock repository for %s: %w", branch, err))
			return
		}
		defer unlock()
	}

	remoteURL, err := runner.Output(shipCtx, repoDir, "remote", "get-url", "--push", "--all", "origin")
	if err != nil || remoteURL == "" {
		logWarn(fmt.Errorf("cannot determine push URL for origin: %v", err))
		return
	}
	pushURLs := strings.Split(remoteURL, "\n")
	target := pushURLs[0]
	info := parseRemoteRepoInfo(target, bundle)
	runner = runner.withRemoteAuth(target, info)

	// Step 1: Secret scan on added diff lines before any network push.
	pushSource := "refs/heads/" + branch
	var findings []string
	var diffErr error
	if work.localWorktree != nil && work.localWorktree.taskModel {
		pushSource, diffErr = runner.Output(shipCtx, repoDir, "rev-parse", "--verify", pushSource+"^{commit}")
		if diffErr == nil {
			findings, diffErr = scanTaskHistory(shipCtx, runner, repoDir, pushSource, target, *res)
		}
	} else {
		findings, diffErr = scanGitDiffForSecrets(shipCtx, runner, repoDir, baseCommit, branch)
	}
	if diffErr != nil {
		logWarn(fmt.Errorf("baton ship diff scan on %s failed: %w", branch, diffErr))
		return
	}
	if len(findings) > 0 {
		msg := fmt.Sprintf("potential secret detected in diff (%s); push blocked", strings.Join(findings, ", "))
		out.Outcome = "failed"
		out.FailureKind = agent.FailurePermanent
		out.FailureCode = FailureCodeShipSecretDetected
		out.FailureMessage = redact(msg)
		out.FinalText = ""
		return
	}

	if len(pushURLs) > 1 {
		out.FinalText += fmt.Sprintf("\n\n%d additional push URL(s) on origin were not pushed to.", len(pushURLs)-1)
	}
	if info.Provider == "" || info.Token == "" {
		logWarn(errors.New("missing remote hosting provider or token for PR destination"))
		return
	}
	// Hooks are disabled. Include historical pointers removed in a later commit.
	pointers, err := runner.Output(shipCtx, repoDir, "log", "--format=%H", "--max-count=1", "--root", "-m", "-G", "^version https://git-lfs[.]github[.]com/spec/v1$", pushSource, "--")
	if err != nil {
		logWarn(fmt.Errorf("inspect Git LFS pointers: %w", err))
		return
	}
	if pointers == "" {
		pointers, err = runner.Output(shipCtx, repoDir, "log", "--format=%H", "--max-count=1", "--root", "-m", "-G", "(^|[[:space:]])filter=lfs([[:space:]]|$)", pushSource, "--", ":(glob)**/.gitattributes")
		if err != nil {
			logWarn(fmt.Errorf("inspect Git LFS attributes: %w", err))
			return
		}
	}
	if pointers != "" {
		// SSH remotes negotiate their LFS endpoint with git-lfs-authenticate.
		lfsEndpoint := ""
		if strings.HasPrefix(target, "https://") {
			lfsEndpoint = strings.TrimRight(target, "/") + "/info/lfs"
		}
		if _, err := runner.Output(shipCtx, repoDir, "-c", "lfs.allowincompletepush=false", "-c", "remote.baton-delivery.url="+target, "-c", "remote.baton-delivery.pushurl="+target, "-c", "lfs.url="+lfsEndpoint, "-c", "lfs.pushurl="+lfsEndpoint, "-c", "remote.baton-delivery.lfspushurl="+lfsEndpoint, "lfs", "push", "--all", "baton-delivery", pushSource); err != nil {
			out.FailureCode = "ship_lfs_upload_failed"
			logWarn(fmt.Errorf("Git LFS objects were not uploaded: %w", err))
			return
		}
	}
	pushArgs := []string{"push", "--", target, pushSource + ":refs/heads/" + branch}
	if pushOut, pushErr := runner.Combined(shipCtx, repoDir, pushArgs...); pushErr != nil {
		logWarn(fmt.Errorf("baton ship push %s failed: %s: %w", branch, redactGitDiagnostic(pushOut), pushErr))
		return
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: shipHTTPTimeout}
	}

	prURL, prErr := createOrReuseDraftPR(shipCtx, httpClient, info, *res, bundle, branch, out.FinalText)
	if prErr != nil {
		logWarn(fmt.Errorf("baton ship draft PR creation for %s failed: %w", branch, prErr))
		return
	}
	out.PRURL = prURL
}

func buildShipPRTitleAndBody(bundle *protocol.RunExecutionBundle, finalText string) (string, string) {
	title := "Automated changes"
	var body strings.Builder
	if bundle != nil {
		switch {
		case bundle.Issue.Identifier != "" && bundle.Issue.Title != "":
			title = fmt.Sprintf("[%s] %s", bundle.Issue.Identifier, bundle.Issue.Title)
		case bundle.Issue.Title != "":
			title = bundle.Issue.Title
		case bundle.Issue.Identifier != "":
			title = bundle.Issue.Identifier
		}
		if bundle.Issue.Identifier != "" {
			fmt.Fprintf(&body, "Baton issue: **%s**\n\n", bundle.Issue.Identifier)
		}
	}
	summary := strings.TrimSpace(truncateUTF8(finalText, maxShipPRBodyBytes))
	if summary != "" {
		body.WriteString(summary)
	} else {
		body.WriteString("Automated draft pull request opened by Baton Ship.")
	}
	return title, body.String()
}

func resolveShipBaseBranch(ctx context.Context, client *http.Client, info remoteRepoInfo, res protocol.ProjectResourceSnapshot) string {
	if b := strings.TrimSpace(res.BaseBranch); b != "" {
		return b
	}
	if ref := strings.TrimSpace(res.GitRef); ref != "" && ref != "HEAD" && !rawCommitSHAPattern.MatchString(ref) {
		return strings.TrimPrefix(ref, "refs/heads/")
	}
	if info.Provider == "gitlab" {
		endpoint := fmt.Sprintf("%s/projects/%s", info.APIBase, url.PathEscape(info.Owner+"/"+info.Repo))
		var proj struct {
			DefaultBranch string `json:"default_branch"`
		}
		if doShipJSON(ctx, client, http.MethodGet, endpoint, info, nil, &proj) == nil && proj.DefaultBranch != "" {
			return proj.DefaultBranch
		}
	} else {
		endpoint := fmt.Sprintf("%s/repos/%s/%s", info.APIBase, url.PathEscape(info.Owner), url.PathEscape(info.Repo))
		var repo struct {
			DefaultBranch string `json:"default_branch"`
		}
		if doShipJSON(ctx, client, http.MethodGet, endpoint, info, nil, &repo) == nil && repo.DefaultBranch != "" {
			return repo.DefaultBranch
		}
	}
	return "main"
}

func createOrReuseDraftPR(
	ctx context.Context,
	client *http.Client,
	info remoteRepoInfo,
	res protocol.ProjectResourceSnapshot,
	bundle *protocol.RunExecutionBundle,
	branch string,
	finalText string,
) (string, error) {
	title, body := buildShipPRTitleAndBody(bundle, finalText)
	if info.Provider == "gitlab" {
		projectID := url.PathEscape(info.Owner + "/" + info.Repo)
		listURL := fmt.Sprintf("%s/projects/%s/merge_requests?source_branch=%s&state=opened",
			info.APIBase, projectID, url.QueryEscape(branch))
		var existing []struct {
			WebURL string `json:"web_url"`
		}
		if err := doShipJSON(ctx, client, http.MethodGet, listURL, info, nil, &existing); err == nil {
			for _, mr := range existing {
				if mr.WebURL != "" {
					return info.checkedPR(mr.WebURL)
				}
			}
		}
		base := resolveShipBaseBranch(ctx, client, info, res)
		draftTitle := title
		if !strings.HasPrefix(strings.ToLower(draftTitle), "draft:") {
			draftTitle = "Draft: " + draftTitle
		}
		createURL := fmt.Sprintf("%s/projects/%s/merge_requests", info.APIBase, projectID)
		var created struct {
			WebURL string `json:"web_url"`
		}
		err := doShipJSON(ctx, client, http.MethodPost, createURL, info, map[string]any{
			"source_branch": branch,
			"target_branch": base,
			"title":         draftTitle,
			"description":   body,
		}, &created)
		if err != nil {
			return "", err
		}
		if created.WebURL == "" {
			return "", errors.New("gitlab merge request response did not include web_url")
		}
		return info.checkedPR(created.WebURL)
	}

	// GitHub REST API
	ownerEsc, repoEsc := url.PathEscape(info.Owner), url.PathEscape(info.Repo)
	listURL := fmt.Sprintf("%s/repos/%s/%s/pulls?head=%s&state=open",
		info.APIBase, ownerEsc, repoEsc, url.QueryEscape(info.Owner+":"+branch))
	var existing []struct {
		HTMLURL string `json:"html_url"`
	}
	if err := doShipJSON(ctx, client, http.MethodGet, listURL, info, nil, &existing); err == nil {
		for _, pr := range existing {
			if pr.HTMLURL != "" {
				return info.checkedPR(pr.HTMLURL)
			}
		}
	}

	base := resolveShipBaseBranch(ctx, client, info, res)
	createURL := fmt.Sprintf("%s/repos/%s/%s/pulls", info.APIBase, ownerEsc, repoEsc)
	var created struct {
		HTMLURL string `json:"html_url"`
	}
	err := doShipJSON(ctx, client, http.MethodPost, createURL, info, map[string]any{
		"title": title,
		"head":  branch,
		"base":  base,
		"body":  body,
		"draft": true,
	}, &created)
	if err != nil {
		return "", err
	}
	if created.HTMLURL == "" {
		return "", errors.New("github pull request response did not include html_url")
	}
	return info.checkedPR(created.HTMLURL)
}

func doShipJSON(ctx context.Context, client *http.Client, method, endpoint string, info remoteRepoInfo, reqBody any, dst any) error {
	if !validAPIOrigin(info.Provider, info.Host, endpoint) {
		return errors.New("hosting API origin does not match repository")
	}
	var bodyReader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if info.Provider == "gitlab" {
		req.Header.Set("PRIVATE-TOKEN", info.Token)
	} else {
		req.Header.Set("Authorization", "Bearer "+info.Token)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}

	scoped := *client
	scoped.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if next.URL.Scheme != req.URL.Scheme || !strings.EqualFold(next.URL.Host, req.URL.Host) {
			return errors.New("hosting API redirected to a different origin")
		}
		if len(via) >= 10 {
			return errors.New("too many hosting API redirects")
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(next, via)
		}
		return nil
	}
	resp, err := scoped.Do(req)
	if err != nil {
		// Redirect failures may quote the Location URL supplied by the server.
		if clean := agent.NewRedactor(info.Token).RedactString(err.Error()); clean != err.Error() {
			return errors.New(clean)
		}
		return err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := truncateUTF8(agent.NewRedactor(info.Token).RedactString(strings.TrimSpace(string(respBytes))), 512)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	if dst != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, dst); err != nil {
			return err
		}
	}
	return nil
}
