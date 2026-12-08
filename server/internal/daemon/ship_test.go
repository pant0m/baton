package daemon

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestScanDiffForSecrets(t *testing.T) {
	t.Parallel()
	openAISecret := "sk-" + "proj_AbCdEfGhIjKlMnOpQrStUvWxYz1234"
	ghSecret := "ghp_" + "0123456789abcdefghijklmnopqrstuvwxyzAB"
	ghPatSecret := "github_pat_" + "0123456789abcdefghijklmnopqrstuvwxyzAB"
	awsSecret := "AKIA" + "IOSFODNN7EXAMPLE"
	slackSecret := "xoxb-" + "123456789012-1234567890123-abcdef"
	pemHeader := "-----BEGIN " + "OPENSSH PRIVATE KEY-----"
	batonSecret := "bat_" + "0123456789abcdef0123456789abcdef"

	diff := strings.Join([]string{
		"diff --git a/app.env b/app.env",
		"--- a/app.env",
		"+++ b/app.env",
		"+OPENAI_API_KEY=" + openAISecret,
		"+GH=" + ghSecret,
		"+GHPAT=" + ghPatSecret,
		"+AWS=" + awsSecret,
		"+SLACK=" + slackSecret,
		"+" + pemHeader,
		"+BATON=" + batonSecret,
		"diff --git a/removed.env b/removed.env",
		"--- a/removed.env",
		"+++ b/removed.env",
		"-OLD_KEY=" + openAISecret,
		" UNCHANGED=" + awsSecret,
		"diff --git a/pnpm-lock.yaml b/pnpm-lock.yaml",
		"--- a/pnpm-lock.yaml",
		"+++ b/pnpm-lock.yaml",
		"+integrity: " + ghSecret,
	}, "\n")

	findings := ScanDiffForSecrets(diff)
	if len(findings) != 6 {
		t.Fatalf("findings = %v, want 6 distinct secret categories on app.env", findings)
	}
	joined := strings.Join(findings, " | ")
	for _, secret := range []string{openAISecret, ghSecret, ghPatSecret, awsSecret, slackSecret, batonSecret} {
		if strings.Contains(joined, secret) {
			t.Fatalf("ScanDiffForSecrets leaked raw secret in findings: %s", joined)
		}
	}
	if strings.Contains(joined, "removed.env") || strings.Contains(joined, "pnpm-lock.yaml") {
		t.Fatalf("unexpected finding on removed line or lockfile: %v", findings)
	}
}

func initBareAndCloneRepo(t *testing.T, owner, repo string) (bareDir, cloneDir string) {
	t.Helper()
	ctx := t.Context()
	runner := localGit(WorkspaceConfig{AllowFileGitURLs: true})

	root, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bareDir = filepath.Join(root, owner, repo+".git")
	if err := os.MkdirAll(bareDir, 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := runner.Combined(ctx, bareDir, "init", "--bare", "-b", "main"); err != nil {
		t.Fatalf("git init --bare: %s: %v", out, err)
	}

	browseRoot, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cloneDir = filepath.Join(browseRoot, repo)
	if out, err := runner.Combined(ctx, "", "clone", bareDir, cloneDir); err != nil {
		t.Fatalf("git clone: %s: %v", out, err)
	}
	for _, kv := range [][2]string{{"user.name", "Test User"}, {"user.email", "test@example.com"}} {
		if out, err := runner.Combined(ctx, cloneDir, "config", kv[0], kv[1]); err != nil {
			t.Fatalf("git config: %s: %v", out, err)
		}
	}
	if err := os.WriteFile(filepath.Join(cloneDir, "README.md"), []byte("# Demo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := runner.Combined(ctx, cloneDir, "add", "README.md"); err != nil {
		t.Fatalf("git add: %s: %v", out, err)
	}
	if out, err := runner.Combined(ctx, cloneDir, "commit", "-m", "initial commit"); err != nil {
		t.Fatalf("git commit: %s: %v", out, err)
	}
	if out, err := runner.Combined(ctx, cloneDir, "push", "-u", "origin", "main"); err != nil {
		t.Fatalf("git push initial: %s: %v", out, err)
	}
	return bareDir, cloneDir
}

func deliveryTestHost(t *testing.T, bare string, api http.Handler) *httptest.Server {
	t.Helper()
	g := workspaceGit(WorkspaceConfig{AllowFileGitURLs: true})
	if _, err := g.Output(t.Context(), bare, "config", "http.receivepack", "true"); err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(filepath.Dir(bare)), "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, ".git/") && !strings.Contains(r.URL.Path, "/info/lfs/") {
			backend.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("HOME", t.TempDir())
	cert := filepath.Join(os.Getenv("HOME"), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Output(t.Context(), "", "config", "--global", "http.sslCAInfo", cert); err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestBatonShipPushDraftPRAndReuse(t *testing.T) {
	ctx := t.Context()
	bareDir, cloneDir := initBareAndCloneRepo(t, "acme", "widgets")
	fixtureGit := workspaceGit(WorkspaceConfig{AllowFileGitURLs: true})
	if _, err := fixtureGit.Output(ctx, cloneDir, "remote", "set-url", "--push", "origin", bareDir); err != nil {
		t.Fatal(err)
	}
	if _, err := fixtureGit.Output(ctx, cloneDir, "remote", "set-url", "origin", filepath.Join(filepath.Dir(bareDir), "fetch-only.git")); err != nil {
		t.Fatal(err)
	}
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	const ghToken = "ghp_testShipTokenValue0123456789abcdef"
	var listCalls, createCalls atomic.Int32
	var createdPayload map[string]any

	ghServer := deliveryTestHost(t, bareDir, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+ghToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls":
			n := listCalls.Add(1)
			if n >= 2 {
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"html_url": "https://" + r.Host + "/acme/widgets/pull/42"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode([]any{})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets":
			_ = json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/pulls":
			createCalls.Add(1)
			_ = json.NewDecoder(r.Body).Decode(&createdPayload)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"html_url": "https://" + r.Host + "/acme/widgets/pull/42",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	if _, err := fixtureGit.Output(ctx, cloneDir, "remote", "set-url", "--push", "origin", ghServer.URL+"/acme/widgets.git"); err != nil {
		t.Fatal(err)
	}

	wsID, projID, issueID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	locks := &DirLocks{}
	wsCfg := WorkspaceConfig{DataDir: dataDir, BrowseRoot: browseRoot, MachineID: "m1", AllowFileGitURLs: true}
	res := protocol.ProjectResourceSnapshot{
		ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir,
		Mode: "worktree", AutoPR: true, BaseBranch: "main",
	}

	runShipTurn := func(fileName, content string) runExecutionOutcome {
		t.Helper()
		bundle := &protocol.RunExecutionBundle{
			Run: protocol.RunDescriptor{
				ID: uuid.New(), WorkspaceID: wsID, Scope: "issue", IssueID: issueID, AgentID: agentID,
			},
			Issue:   protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-7", Title: "Add feature"},
			Project: &protocol.ProjectSnapshot{ID: projID, Name: "Widgets", Resources: []protocol.ProjectResourceSnapshot{res}},
			Agent: protocol.AgentExecutionConfig{
				ID: agentID, Name: "Builder",
				EnvVars: map[string]string{
					"GITHUB_API_URL": ghServer.URL,
					"GITHUB_TOKEN":   ghToken,
				},
			},
		}
		work, release, err := prepareWorkspace(ctx, wsCfg, locks, bundle)
		if err != nil {
			t.Fatalf("prepareWorkspace: %v", err)
		}
		defer release()

		if fileName == "feature.go" {
			if _, err := fixtureGit.Output(ctx, cloneDir, "remote", "set-url", "--add", "--push", "origin", filepath.Join(dataDir, "absent.git")); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(work.Name(), fileName), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		wtOut, err := work.localWorktree.finalize(ctx)
		if err != nil {
			t.Fatalf("finalize worktree: %v", err)
		}
		outcome := runExecutionOutcome{
			Result:     agent.Result{Outcome: "completed", FinalText: "Implemented feature cleanly."},
			BranchName: wtOut.Branch,
		}
		shipCompletedRun(ctx, locks, work, bundle, &outcome, ShipOptions{
			AllowFileGitURLs: true,
			HTTPClient:       ghServer.Client(),
			Log:              func(err error) { t.Errorf("unexpected ship warning: %v", err) },
		})
		return outcome
	}

	// First run: pushes to bare origin and creates draft PR #42.
	first := runShipTurn("feature.go", "package widgets\n")
	if first.Outcome != "completed" || first.PRURL != ghServer.URL+"/acme/widgets/pull/42" {
		t.Fatalf("first ship outcome = %+v", first)
	}
	if !strings.Contains(first.FinalText, "1 additional push URL") {
		t.Fatal("missing skipped destination in result")
	}
	if createCalls.Load() != 1 {
		t.Fatalf("createCalls = %d, want 1", createCalls.Load())
	}
	if createdPayload["title"] != "[BAT-7] Add feature" || createdPayload["draft"] != true || createdPayload["base"] != "main" {
		t.Fatalf("created PR payload = %+v", createdPayload)
	}

	// Verify branch actually pushed to bare origin!
	runner := localGit(wsCfg)
	if tip, err := runner.Output(ctx, bareDir, "rev-parse", "--verify", "refs/heads/"+first.BranchName); err != nil || tip == "" {
		t.Fatalf("expected branch %s on bare origin: %v", first.BranchName, err)
	}

	// Second run on same issue/agent continues branch and reuses existing open PR without creating a duplicate!
	second := runShipTurn("feature2.go", "package widgets\n// part 2\n")
	if second.Outcome != "completed" || second.PRURL != ghServer.URL+"/acme/widgets/pull/42" {
		t.Fatalf("second ship outcome = %+v", second)
	}
	if createCalls.Load() != 1 {
		t.Fatalf("expected existing PR reuse, got createCalls = %d", createCalls.Load())
	}
}

func TestBatonShipBlocksSecretLeakBeforePush(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	bareDir, cloneDir := initBareAndCloneRepo(t, "acme", "secrets-repo")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var apiCalled atomic.Bool
	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		apiCalled.Store(true)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ghServer.Close()

	wsID, projID, issueID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	locks := &DirLocks{}
	wsCfg := WorkspaceConfig{DataDir: dataDir, BrowseRoot: browseRoot, MachineID: "m1", AllowFileGitURLs: true}
	res := protocol.ProjectResourceSnapshot{
		ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir,
		Mode: "worktree", AutoPR: true,
	}
	bundle := &protocol.RunExecutionBundle{
		Run:     protocol.RunDescriptor{ID: uuid.New(), WorkspaceID: wsID, Scope: "issue", IssueID: issueID, AgentID: agentID},
		Issue:   protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-9", Title: "Configure auth"},
		Project: &protocol.ProjectSnapshot{ID: projID, Name: "Auth", Resources: []protocol.ProjectResourceSnapshot{res}},
		Agent: protocol.AgentExecutionConfig{
			ID: agentID, Name: "Builder",
			EnvVars: map[string]string{"GITHUB_API_URL": ghServer.URL, "GITHUB_TOKEN": "gh-token"},
		},
	}

	work, release, err := prepareWorkspace(ctx, wsCfg, locks, bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	leakedKey := "sk-" + "live_SuperSecretCredentialValue123456"
	if err := os.WriteFile(filepath.Join(work.Name(), "config.go"), []byte("package auth\nconst Key = \""+leakedKey+"\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	wtOut, err := work.localWorktree.finalize(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	outcome := runExecutionOutcome{
		Result:     agent.Result{Outcome: "completed", FinalText: "Done"},
		BranchName: wtOut.Branch,
	}
	shipCompletedRun(ctx, locks, work, bundle, &outcome, ShipOptions{
		AllowFileGitURLs: true,
		HTTPClient:       ghServer.Client(),
		Log:              func(err error) { logBuf.WriteString(err.Error()) },
	})

	if outcome.Outcome != "failed" || outcome.FailureKind != agent.FailurePermanent || outcome.FailureCode != FailureCodeShipSecretDetected {
		t.Fatalf("outcome = %+v, want failed / permanent / %q", outcome, FailureCodeShipSecretDetected)
	}
	if strings.Contains(outcome.FailureMessage, leakedKey) || strings.Contains(logBuf.String(), leakedKey) {
		t.Fatal("leaked raw secret into failure message or log")
	}
	if apiCalled.Load() {
		t.Fatal("GitHub API should never be called when secret scan fails")
	}
	// Verify branch was NOT pushed to bare origin!
	runner := localGit(wsCfg)
	if _, err := runner.Output(ctx, bareDir, "rev-parse", "--verify", "refs/heads/"+wtOut.Branch); err == nil {
		t.Fatalf("branch %s was pushed to origin despite secret leak!", wtOut.Branch)
	}
}

func TestBatonShipAddCoAuthoredByTrailerAndIdempotency(t *testing.T) {
	t.Parallel()
	// Idempotency of trailer helper.
	once := appendCoAuthoredByTrailer("chore(baton): uncommitted changes from run")
	want := "chore(baton): uncommitted changes from run\n\nCo-authored-by: Baton Agent <agent@baton.local>"
	if once != want {
		t.Fatalf("once = %q, want %q", once, want)
	}
	if twice := appendCoAuthoredByTrailer(once); twice != once {
		t.Fatalf("appendCoAuthoredByTrailer not idempotent: %q", twice)
	}
	if ci := appendCoAuthoredByTrailer("msg\n\nco-authored-by: baton agent <agent@baton.local>\n"); strings.Count(strings.ToLower(ci), "co-authored-by:") != 1 {
		t.Fatalf("case-insensitive idempotency failed: %q", ci)
	}

	// End-to-end worktree commit with AddCoAuthoredBy true vs false.
	ctx := t.Context()
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "enabled", false: "disabled"}[enabled], func(t *testing.T) {
			_, cloneDir := initBareAndCloneRepo(t, "acme", "coauthor-repo")
			browseRoot := filepath.Dir(cloneDir)
			dataDir, err := canonicalPath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			wsID, projID, issueID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			locks := &DirLocks{}
			wsCfg := WorkspaceConfig{DataDir: dataDir, BrowseRoot: browseRoot, MachineID: "m1", AllowFileGitURLs: true}
			res := protocol.ProjectResourceSnapshot{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
			}
			bundle := &protocol.RunExecutionBundle{
				Run:             protocol.RunDescriptor{ID: uuid.New(), WorkspaceID: wsID, Scope: "issue", IssueID: issueID, AgentID: agentID},
				Issue:           protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-55", Title: "Co-author check"},
				Project:         &protocol.ProjectSnapshot{ID: projID, Name: "CoAuthor", Resources: []protocol.ProjectResourceSnapshot{res}},
				Agent:           protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
				AddCoAuthoredBy: enabled,
			}
			work, release, err := prepareWorkspace(ctx, wsCfg, locks, bundle)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if err := os.WriteFile(filepath.Join(work.Name(), "hello.txt"), []byte("hello\n"), 0600); err != nil {
				t.Fatal(err)
			}
			wtOut, err := work.localWorktree.finalize(ctx)
			if err != nil {
				t.Fatal(err)
			}
			commitBody, err := localGit(wsCfg).Output(ctx, cloneDir, "log", "-1", "--format=%B", wtOut.Branch)
			if err != nil {
				t.Fatal(err)
			}
			hasTrailer := strings.Contains(commitBody, batonCoAuthoredByTrailer)
			if hasTrailer != enabled {
				t.Fatalf("AddCoAuthoredBy=%v: commit message = %q", enabled, commitBody)
			}
		})
	}
}

func runTaskShipTest(t *testing.T, model, base string, review, secret, removed bool) (runExecutionOutcome, bool) {
	t.Helper()
	f := newTaskRepo(t)
	f.b.BranchModel = model
	f.cfg.AllowFileGitURLs = true
	remote := filepath.Join(t.TempDir(), "team", "history.git")
	f.git(t, f.repo, "init", "--bare", remote)
	f.git(t, f.repo, "remote", "add", "origin", remote)
	f.git(t, f.repo, "push", "origin", "main")
	api := deliveryTestHost(t, remote, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, "[]")
		} else {
			fmt.Fprintf(w, `{"html_url":"https://%s/team/history/pull/1"}`, r.Host)
		}
	}))
	f.git(t, f.repo, "remote", "set-url", "--push", "origin", api.URL+"/team/history.git")
	f.b.Agent.EnvVars = map[string]string{"GITHUB_API_URL": api.URL, "GITHUB_TOKEN": "history-fixture-token"}
	res := &f.b.Project.Resources[0]
	res.BaseBranch = base
	w, release := f.prepare(t)
	if secret {
		writeTestFile(t, filepath.Join(w.workDir, "key.txt"), "ghp_"+strings.Repeat("A", 30))
		if removed {
			f.git(t, w.workDir, "add", "key.txt")
			f.git(t, w.workDir, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "add key")
			f.git(t, w.workDir, "rm", "key.txt")
			f.git(t, w.workDir, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "remove key")
		}
	} else {
		writeTestFile(t, filepath.Join(w.workDir, "first"), "first")
	}
	first, err := w.finalize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	release()
	if review {
		f.b.Run.TriggerKind = "squad_parallel"
	}
	res.AutoPR = true
	w, release = f.prepare(t)
	defer release()
	writeTestFile(t, filepath.Join(w.workDir, "second"), "clean")
	out, err := w.finalize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	result := runExecutionOutcome{Result: agent.Result{Outcome: "completed"}, BranchName: out.Branch}
	shipCompletedRun(t.Context(), &f.locks, &workspace{localWorktree: w, resource: res}, f.b, &result, ShipOptions{AllowFileGitURLs: true, HTTPClient: api.Client()})
	_, err = localGit(f.cfg).Output(t.Context(), remote, "rev-parse", "--verify", "refs/heads/"+first.Branch)
	return result, err == nil
}

func TestShipScansEarlierRunsOnTaskBranch(t *testing.T) {
	for _, removed := range []bool{false, true} {
		out, pushed := runTaskShipTest(t, "task", "main", false, true, removed)
		if out.Outcome != "failed" || out.FailureCode != FailureCodeShipSecretDetected || pushed {
			t.Fatalf("removed=%v outcome=%+v pushed=%v", removed, out, pushed)
		}
	}
}
func TestShipSkipsPushWhenScanBaseUnresolvable(t *testing.T) {
	out, pushed := runTaskShipTest(t, "task", "", false, false, false)
	if pushed || out.Outcome != "failed" {
		t.Fatalf("%+v pushed=%v", out, pushed)
	}
}
func TestShipSkippedForReadOnlyRun(t *testing.T) {
	out, pushed := runTaskShipTest(t, "task", "main", true, false, false)
	if pushed || out.Outcome != "completed" {
		t.Fatalf("%+v pushed=%v", out, pushed)
	}
}
func TestShipLegacyScanRangeUnchanged(t *testing.T) {
	out, pushed := runTaskShipTest(t, "", "main", false, true, false)
	if !pushed || out.Outcome != "completed" || out.PRURL == "" {
		t.Fatalf("%+v pushed=%v", out, pushed)
	}
}

func TestShipPushesCleanTaskHistory(t *testing.T) {
	out, pushed := runTaskShipTest(t, "task", "main", false, false, false)
	if !pushed || out.Outcome != "completed" || out.PRURL == "" {
		t.Fatalf("%+v pushed=%v", out, pushed)
	}
}
func TestShipScansMergedSourceHistory(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	f.cfg.AllowFileGitURLs = true
	remote := filepath.Join(t.TempDir(), "origin.git")
	f.git(t, f.repo, "init", "--bare", remote)
	f.git(t, f.repo, "remote", "add", "origin", remote)
	f.git(t, f.repo, "push", "origin", "main")
	w, release := f.prepare(t)
	defer release()
	f.git(t, f.repo, "switch", "-c", "source")
	writeTestFile(t, filepath.Join(f.repo, "secret"), "ghp_"+strings.Repeat("A", 30))
	f.git(t, f.repo, "add", "secret")
	f.git(t, f.repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "secret")
	f.git(t, f.repo, "rm", "secret")
	f.git(t, f.repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "remove secret")
	f.git(t, f.repo, "switch", "main")
	f.git(t, w.workDir, "-c", "user.name=Test", "-c", "user.email=test@example.test", "merge", "--no-ff", "--no-edit", "source")
	out, err := w.finalize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	res := &f.b.Project.Resources[0]
	res.BaseBranch = "main"
	res.AutoPR = true
	result := runExecutionOutcome{BranchName: out.Branch}
	result.Outcome = "completed"
	shipCompletedRun(t.Context(), &f.locks, &workspace{localWorktree: w, resource: res}, f.b, &result, ShipOptions{AllowFileGitURLs: true})
	if result.FailureCode != FailureCodeShipSecretDetected || f.git(t, f.repo, "ls-remote", "origin", "refs/heads/"+w.branch) != "" {
		t.Fatalf("ship: %+v", result)
	}
}

func TestReadyPullRequestRetryAfterLostReply(t *testing.T) {
	t.Parallel()
	var draft atomic.Bool
	draft.Store(true)
	var writes atomic.Int32
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing RPC credential")
		}
		switch r.URL.Path {
		case "/repos/acme/demo/pulls/12":
			_ = json.NewEncoder(w).Encode(map[string]any{"draft": draft.Load(), "node_id": "pr12"})
		case "/graphql":
			var body struct {
				Query     string
				Variables map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !strings.Contains(body.Query, "markPullRequestReadyForReview") || body.Variables["id"] != "pr12" {
				t.Error("wrong mutation")
			}
			draft.Store(false)
			writes.Add(1)
			http.Error(w, "lost reply", 502)
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer host.Close()
	in := protocol.ReadyPullRequestRequest{URL: host.URL + "/acme/demo/pull/12", Provider: "github", Repo: "acme/demo", Number: 12, Env: map[string]string{"GITHUB_API_URL": host.URL, "GITHUB_TOKEN": "fixture"}}
	if err := markPullRequestReadyWithClient(t.Context(), in, host.Client()); err == nil {
		t.Fatal("lost reply was accepted")
	}
	if err := markPullRequestReadyWithClient(t.Context(), in, host.Client()); err != nil || writes.Load() != 1 {
		t.Fatal(err, writes.Load())
	}
}

func TestReadyGitLabMergeRequestPreservesTitleOnRetry(t *testing.T) {
	t.Parallel()
	var draft atomic.Bool
	draft.Store(true)
	var updates atomic.Int32
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/projects/team%2Fsub%2Frepo/merge_requests/3" || r.Header.Get("PRIVATE-TOKEN") != "fixture" {
			t.Error(r.URL.EscapedPath())
		}
		if r.Method == http.MethodPut {
			var change struct{ Title string }
			if err := json.NewDecoder(r.Body).Decode(&change); err != nil || change.Title != "Fix acceptance" {
				t.Error(change, err)
			}
			updates.Add(1)
			draft.Store(false)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"draft": draft.Load(), "title": "Draft: Fix acceptance"})
	}))
	defer host.Close()
	in := protocol.ReadyPullRequestRequest{URL: host.URL + "/team/sub/repo/-/merge_requests/3", Provider: "gitlab", Repo: "team/sub/repo", Number: 3, Env: map[string]string{"GITLAB_API_URL": host.URL, "GITLAB_TOKEN": "fixture"}}
	for range 2 {
		if err := markPullRequestReadyWithClient(t.Context(), in, host.Client()); err != nil {
			t.Fatal(err)
		}
	}
	if updates.Load() != 1 {
		t.Fatal(updates.Load())
	}
}

func TestReadyPullRequestUsesOnlyDeliveryCredentials(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "daemon-account")
	t.Setenv("GITLAB_TOKEN", "daemon-account")
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached code host without a delivery credential")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer host.Close()
	for _, provider := range []string{"github", "gitlab"} {
		err := markPullRequestReady(t.Context(), protocol.ReadyPullRequestRequest{
			Provider: provider, Repo: "acme/demo", Number: 12,
			Env: map[string]string{"GITHUB_API_URL": host.URL, "GITLAB_API_URL": host.URL},
		})
		if err == nil {
			t.Fatal("missing delivery credential was accepted", provider)
		}
	}
}

func TestShipResponseRedactsCredential(t *testing.T) {
	t.Parallel()
	info := remoteRepoInfo{Provider: "gitlab", Token: "test-private-credential"}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, info.Token, 403) }))
	defer srv.Close()
	info.Host = strings.TrimPrefix(srv.URL, "https://")
	err := doShipJSON(t.Context(), srv.Client(), "GET", srv.URL, info, nil, nil)
	if err == nil || strings.Contains(err.Error(), info.Token) {
		t.Fatal("response text exposed test credential")
	}
}

func TestShipRedirectStaysOnAPIOrigin(t *testing.T) {
	t.Parallel()
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("request reached another origin") }))
	defer target.Close()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) }))
	defer api.Close()
	if err := doShipJSON(t.Context(), api.Client(), "GET", api.URL, remoteRepoInfo{Provider: "gitlab", Host: strings.TrimPrefix(api.URL, "https://")}, nil, nil); err == nil {
		t.Fatal("cross-origin redirect allowed")
	}
}

func TestShipFromPreparedMirror(t *testing.T) {
	ctx := t.Context()
	bare, _ := initBareAndCloneRepo(t, "acme", "mirror")
	api := deliveryTestHost(t, bare, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			_ = json.NewEncoder(w).Encode(map[string]string{"html_url": "https://" + r.Host + "/acme/mirror/pull/1"})
		} else {
			_ = json.NewEncoder(w).Encode([]string{})
		}
	}))
	defer api.Close()
	cfg := WorkspaceConfig{AllowFileGitURLs: true}
	res := protocol.ProjectResourceSnapshot{URL: api.URL + "/acme/mirror.git", GitRef: "main", BaseBranch: "main", AutoPR: true}
	b := &protocol.RunExecutionBundle{Agent: protocol.AgentExecutionConfig{EnvVars: map[string]string{"GITHUB_TOKEN": "fixture", "GITHUB_API_URL": api.URL}}}
	dir := filepath.Join(t.TempDir(), "work")
	if err := prepareWorktree(ctx, cfg, dir, filepath.Join(t.TempDir(), "mirror.git"), res, b); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	base, err := workspaceGit(cfg).Output(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "result"), "delivery")
	work := &workspace{Root: root, resource: &res, initialCommit: base, strategy: "repo_worktree"}
	out := runExecutionOutcome{Result: agent.Result{Outcome: "completed"}}
	shipCompletedRun(ctx, nil, work, b, &out, ShipOptions{AllowFileGitURLs: true, HTTPClient: api.Client(), Log: func(err error) { t.Error(err) }})
	if out.PRURL != api.URL+"/acme/mirror/pull/1" {
		t.Fatalf("missing delivery: %+v", out)
	}
}

func TestShippingCredentialOrigin(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ remote, key, api string }{
		{"https://github.com/team/repo", "GITHUB_API_URL", "https://other.test"},
		{"https://gitlab.com/team/repo", "GITLAB_API_URL", "https://other.test"},
		{"https://github.com:9443/team/repo", "GITHUB_API_URL", "https://api.github.com"},
		{"https://github.com:9443/team/repo", "GITHUB_API_URL", "https://github.com:9443"},
		{"git@code.test:team/repo", "GITLAB_API_URL", "http://code.test"},
		{"/team/repo", "GITHUB_API_URL", "https://other.test"},
	} {
		info := parseRemoteRepoInfo(tc.remote, &protocol.RunExecutionBundle{Agent: protocol.AgentExecutionConfig{EnvVars: map[string]string{tc.key: tc.api, "GH_TOKEN": "fixture", "GITLAB_TOKEN": "fixture"}}})
		if info.Token != "" {
			t.Errorf("bound %s to %s", tc.remote, info.APIBase)
		}
	}
}

func TestReturnedPRBelongsToRepository(t *testing.T) {
	t.Parallel()
	info := remoteRepoInfo{Host: "github.com", Provider: "github", Owner: "acme", Repo: "demo", Token: "fixture"}
	for _, raw := range []string{"https://github.com/acme/other/pull/1", "https://other.test/acme/demo/pull/1", "https://github.com/acme/demo/pull/1?token=fixture", "https://fixture@github.com/acme/demo/pull/1"} {
		if got, err := info.checkedPR(raw); err == nil || got != "" {
			t.Fatal("accepted unrelated or credential-bearing link")
		}
	}
}

func TestLFSUploadFailurePreventsDelivery(t *testing.T) {
	bare, dir := initBareAndCloneRepo(t, "acme", "lfs")
	cfg := WorkspaceConfig{AllowFileGitURLs: true}
	g := workspaceGit(cfg)
	api := deliveryTestHost(t, bare, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("PR API called before LFS upload") }))
	target := api.URL + "/acme/lfs.git"
	if _, err := g.Output(t.Context(), dir, "remote", "set-url", "--push", "origin", target); err != nil {
		t.Fatal(err)
	}
	base, err := g.Output(t.Context(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Output(t.Context(), dir, "switch", "-c", "delivery"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "asset"), "version https://git-lfs.github.com/spec/v1\noid sha256:"+strings.Repeat("1", 64)+"\nsize 1\n")
	if _, err := commitWorktreeAll(t.Context(), cfg, dir, "pointer"); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git-lfs"), []byte("#!/bin/sh\necho upload-refused >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out := runExecutionOutcome{Result: agent.Result{Outcome: "completed"}, BranchName: "delivery"}
	b := &protocol.RunExecutionBundle{Agent: protocol.AgentExecutionConfig{EnvVars: map[string]string{"GITHUB_API_URL": api.URL, "GH_TOKEN": "fixture"}}}
	shipCompletedRun(t.Context(), nil, &workspace{Root: root, initialCommit: base, resource: &protocol.ProjectResourceSnapshot{AutoPR: true}}, b, &out, ShipOptions{HTTPClient: api.Client()})
	if out.Outcome != "failed" || out.FailureCode != "ship_lfs_upload_failed" || !strings.Contains(out.FailureMessage, "objects were not uploaded") || !strings.Contains(out.FailureMessage, "upload-refused") {
		t.Fatal(out)
	}
	if _, err := g.Output(t.Context(), bare, "rev-parse", "--verify", "refs/heads/delivery"); err == nil {
		t.Error("pushed before upload")
	}
}

func TestShipUploadsLFSObjectsBeforePR(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs required")
	}
	const contents = "asset fixture\n"
	const token = "lfs-delivery-token"
	oid := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
	bare, dir := initBareAndCloneRepo(t, "acme", "assets")
	var uploaded atomic.Bool
	api := deliveryTestHost(t, bare, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/acme/assets.git/info/lfs/objects/batch":
			if _, pass, ok := r.BasicAuth(); !ok || pass != token {
				t.Error("LFS batch missing scoped Git credential")
				http.Error(w, "authentication required", 401)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.git-lfs+json")
			_ = json.NewEncoder(w).Encode(map[string]any{"transfer": "basic", "objects": []map[string]any{{"oid": oid, "size": len(contents), "actions": map[string]any{"upload": map[string]any{"href": "https://" + r.Host + "/acme/assets.git/info/lfs/upload"}}}}})
		case "/acme/assets.git/info/lfs/upload":
			data, err := io.ReadAll(r.Body)
			if err != nil || string(data) != contents {
				t.Error("incorrect uploaded LFS object")
			}
			uploaded.Store(true)
		case "/repos/acme/assets/pulls":
			if !uploaded.Load() {
				t.Error("PR requested before LFS object arrived")
			}
			if r.Method == "GET" {
				fmt.Fprint(w, "[]")
				return
			}
			fmt.Fprintf(w, `{"html_url":"https://%s/acme/assets/pull/1"}`, r.Host)
		default:
			http.NotFound(w, r)
		}
	}))
	g := workspaceGit(WorkspaceConfig{AllowFileGitURLs: true})
	run := func(args ...string) string {
		t.Helper()
		out, err := g.Output(t.Context(), dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("remote", "set-url", "--push", "origin", api.URL+"/acme/assets.git")
	base := run("rev-parse", "HEAD")
	run("switch", "-c", "asset")
	run("lfs", "install", "--local", "--skip-repo")
	writeTestFile(t, filepath.Join(dir, ".gitattributes"), "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	writeTestFile(t, filepath.Join(dir, "sample.bin"), contents)
	run("add", ".")
	run("-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "add LFS asset")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out := runExecutionOutcome{Result: agent.Result{Outcome: "completed"}, BranchName: "asset"}
	b := &protocol.RunExecutionBundle{Agent: protocol.AgentExecutionConfig{EnvVars: map[string]string{"GITHUB_API_URL": api.URL, "GITHUB_TOKEN": token}}}
	shipCompletedRun(t.Context(), nil, &workspace{Root: root, initialCommit: base, resource: &protocol.ProjectResourceSnapshot{AutoPR: true, BaseBranch: "main"}}, b, &out, ShipOptions{HTTPClient: api.Client()})
	if !uploaded.Load() || out.PRURL != api.URL+"/acme/assets/pull/1" {
		t.Fatal(out)
	}
}

func TestShipRequiresPRDestinationBeforePush(t *testing.T) {
	t.Parallel()
	bare, dir := initBareAndCloneRepo(t, "acme", "local")
	g := workspaceGit(WorkspaceConfig{AllowFileGitURLs: true})
	base, err := g.Output(t.Context(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Output(t.Context(), dir, "switch", "-c", "test"); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out := runExecutionOutcome{Result: agent.Result{Outcome: "completed"}, BranchName: "test"}
	shipCompletedRun(t.Context(), nil, &workspace{Root: root, resource: &protocol.ProjectResourceSnapshot{AutoPR: true}, initialCommit: base}, nil, &out, ShipOptions{AllowFileGitURLs: true})
	if _, err := g.Output(t.Context(), bare, "rev-parse", "--verify", "refs/heads/test"); err == nil {
		t.Fatal("pushed without a PR destination")
	}
}
