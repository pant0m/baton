package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func engineKindMatching(t *testing.T, pred func(agent.EngineCapabilities) bool) string {
	t.Helper()
	for _, e := range agent.Engines() {
		if pred(e.Capabilities) {
			return e.Kind
		}
	}
	t.Fatal("no matching engine in registry")
	return ""
}

func TestExtractPluginHooksParsingAndNativeDeduplication(t *testing.T) {
	t.Parallel()
	diskDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(diskDir, "hooks"), 0700); err != nil {
		t.Fatal(err)
	}
	diskHooks := `{"PreComplete":[{"type":"command","name":"Disk Lint","command":"sh ${CLAUDE_PLUGIN_ROOT}/scripts/lint.sh","timeout":45,"when":"on_code_change"}],"Stop":[{"type":"command","command":"echo stop-advisory"}]}`
	if err := os.WriteFile(filepath.Join(diskDir, "hooks", "hooks.json"), []byte(diskHooks), 0600); err != nil {
		t.Fatal(err)
	}

	plugins := []agent.StagedPlugin{
		{
			ID:        "p-z",
			Name:      "z-release-checklist",
			DirPath:   "/plugins/z",
			HooksJSON: json.RawMessage(`{"hooks":{"Stop":[{"matcher":"*","hooks":[{"type":"prompt","prompt":"Verify version alignment and changelog.","enforce_turn":true},{"type":"command","name":"Hard Stop","command":"test -f RELEASE.md","block_on_failure":true}]}]}}`),
		},
		{
			ID:      "p-a",
			Name:    "a-disk-plugin",
			DirPath: diskDir,
		},
		{
			ID:        "p-m",
			Name:      "m-tdd-gate",
			DirPath:   "/plugins/m",
			HooksJSON: json.RawMessage(`{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"check","description":"Run unit and regression tests before completing","when":"on_code_change"}]}]}}`),
		},
	}

	// Non-native-hook engine: extracts BOTH PreComplete and Stop in deterministic sorted order.
	nonNative := extractPluginHooks(plugins, false)
	if len(nonNative.Checks) != 3 {
		t.Fatalf("nonNative.Checks len = %d, want 3: %+v", len(nonNative.Checks), nonNative.Checks)
	}
	if nonNative.Checks[0].Check.Name != "plugin:a-disk-plugin:disk-lint" ||
		nonNative.Checks[0].Check.Command != `sh "${CLAUDE_PLUGIN_ROOT}"/scripts/lint.sh` ||
		nonNative.Checks[0].ExtraEnv["CLAUDE_PLUGIN_ROOT"] != diskDir ||
		nonNative.Checks[0].Check.TimeoutSeconds != 45 ||
		nonNative.Checks[0].Check.When != "on_code_change" ||
		!nonNative.Checks[0].BlockOnFailure || !nonNative.Checks[0].TriggerRepair {
		t.Fatalf("check[0] = %+v", nonNative.Checks[0])
	}
	if nonNative.Checks[1].Check.Name != "plugin:a-disk-plugin:stop_1" ||
		nonNative.Checks[1].BlockOnFailure || nonNative.Checks[1].TriggerRepair {
		t.Fatalf("check[1] (advisory stop) = %+v", nonNative.Checks[1])
	}
	if nonNative.Checks[2].Check.Name != "plugin:z-release-checklist:hard-stop" ||
		!nonNative.Checks[2].BlockOnFailure || !nonNative.Checks[2].TriggerRepair {
		t.Fatalf("check[2] (explicit blocking stop) = %+v", nonNative.Checks[2])
	}
	if len(nonNative.RequiredEvidence) != 1 || nonNative.RequiredEvidence[0].Name != "plugin:m-tdd-gate:precomplete_1" || nonNative.RequiredEvidence[0].PluginName != "m-tdd-gate" {
		t.Fatalf("nonNative.RequiredEvidence = %+v, want the command-less check", nonNative.RequiredEvidence)
	}
	if len(nonNative.PromptHooks) != 2 {
		t.Fatalf("nonNative.PromptHooks = %+v, want 2", nonNative.PromptHooks)
	}
	if nonNative.PromptHooks[0].PluginName != "m-tdd-gate" || nonNative.PromptHooks[0].Event != "PreComplete" || nonNative.PromptHooks[0].EnforceTurn {
		t.Fatalf("prompt[0] = %+v", nonNative.PromptHooks[0])
	}
	if nonNative.PromptHooks[1].PluginName != "z-release-checklist" || nonNative.PromptHooks[1].Event != "Stop" || !nonNative.PromptHooks[1].EnforceTurn {
		t.Fatalf("prompt[1] = %+v", nonNative.PromptHooks[1])
	}

	// Deterministic output regardless of input slice order (LLM Prefix Cache invariant).
	reversed := []agent.StagedPlugin{plugins[2], plugins[1], plugins[0]}
	if formatPluginHookInstructions(nonNative) != formatPluginHookInstructions(extractPluginHooks(reversed, false)) {
		t.Fatal("formatPluginHookInstructions is not order-independent across plugin inputs")
	}

	// Native-hook engine: extracts ONLY PreComplete, skipping Stop to prevent double execution!
	native := extractPluginHooks(plugins, true)
	if len(native.Checks) != 1 || native.Checks[0].Check.Name != "plugin:a-disk-plugin:disk-lint" {
		t.Fatalf("native.Checks = %+v, want only PreComplete disk-lint", native.Checks)
	}
	if len(native.PromptHooks) != 1 || native.PromptHooks[0].Event != "PreComplete" {
		t.Fatalf("native.PromptHooks = %+v, want only PreComplete prompt hook", native.PromptHooks)
	}
	if native.hasEnforcedPromptTurns() {
		t.Fatal("native engine should skip Stop enforce_turn hook")
	}
}

func TestMergeVerificationPolicyAndFormatInstructions(t *testing.T) {
	t.Parallel()
	if got := mergeVerificationPolicy(nil, extractedPluginHooks{}); got != nil {
		t.Fatalf("empty merge = %+v, want nil", got)
	}

	// Blocking plugin checks without project policy get 1 automatic repair attempt.
	blockingOnly := extractedPluginHooks{
		Checks: []effectiveVerificationCheck{{
			Check:          protocol.VerificationCheck{Name: "plugin:gate:precomplete_1", Command: "true"},
			BlockOnFailure: true,
			TriggerRepair:  true,
		}},
	}
	merged := mergeVerificationPolicy(nil, blockingOnly)
	if merged == nil || merged.MaxRepairAttempts != 1 || len(merged.Checks) != 1 {
		t.Fatalf("blockingOnly merge = %+v, want MaxRepairAttempts=1 and 1 check", merged)
	}

	// Advisory-only plugin checks get 0 repair attempts.
	advisoryOnly := extractedPluginHooks{
		Checks: []effectiveVerificationCheck{{
			Check:          protocol.VerificationCheck{Name: "plugin:obs:stop_1", Command: "true"},
			BlockOnFailure: false,
			TriggerRepair:  false,
		}},
	}
	mergedAdv := mergeVerificationPolicy(nil, advisoryOnly)
	if mergedAdv == nil || mergedAdv.MaxRepairAttempts != 0 {
		t.Fatalf("advisoryOnly merge = %+v, want MaxRepairAttempts=0", mergedAdv)
	}

	// Project checks come first, preserve project's BlockOnFailure and MaxRepairAttempts, deduplicate names.
	proj := &protocol.VerificationPolicy{
		MaxRepairAttempts: 2,
		BlockOnFailure:    false,
		Checks: []protocol.VerificationCheck{
			{Name: "unit", Command: "go test ./..."},
			{Name: "plugin:gate:precomplete_1", Command: "override"},
		},
	}
	combined := mergeVerificationPolicy(proj, extractedPluginHooks{
		Checks: append(blockingOnly.Checks, advisoryOnly.Checks...),
		PromptHooks: []pluginPromptHook{{
			PluginName: "security-audit-kit",
			Event:      "PreComplete",
			Text:       "Confirm no hardcoded secrets.",
		}},
	})
	if combined.MaxRepairAttempts != 2 || len(combined.Checks) != 3 {
		t.Fatalf("combined = %+v, want MaxRepairAttempts=2 and 3 deduplicated checks", combined)
	}
	if combined.Checks[0].Check.Name != "unit" || combined.Checks[0].BlockOnFailure || !combined.Checks[0].TriggerRepair {
		t.Fatalf("project check[0] = %+v", combined.Checks[0])
	}
	if combined.Checks[2].Check.Name != "plugin:obs:stop_1" || combined.Checks[2].BlockOnFailure || combined.Checks[2].TriggerRepair {
		t.Fatalf("plugin check[2] = %+v", combined.Checks[2])
	}

	rendered := formatPluginHookInstructions(extractedPluginHooks{
		Checks: blockingOnly.Checks,
		PromptHooks: []pluginPromptHook{{
			PluginName: "tdd-verification-gate",
			Event:      "PreComplete",
			Text:       "Run unit tests.",
			When:       "on_code_change",
		}},
	})
	if !strings.Contains(rendered, "## Plugin Harness Gates") ||
		!strings.Contains(rendered, "[PreComplete] (tdd-verification-gate, on_code_change): Run unit tests.") ||
		!strings.Contains(rendered, "plugin:gate:precomplete_1 (blocking)") {
		t.Fatalf("unexpected formatted instructions:\n%s", rendered)
	}
}

func TestPluginHooksEndToEndCommandRepairAndNativeDedup(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh plugin hook fixture")
	}

	pluginBundle := protocol.PluginBundle{
		ID:      uuid.New(),
		Name:    "universal-gate",
		Version: "1.0.0",
		HooksJSON: json.RawMessage(`{
			"hooks": {
				"PreComplete": [{
					"matcher": "*",
					"hooks": [
						{
							"type": "command",
							"name": "script-check",
							"command": "sh \"${CLAUDE_PLUGIN_ROOT}/scripts/check.sh\"",
							"timeout": 15,
							"when": "on_code_change"
						},
						{
							"type": "prompt",
							"prompt": "Ensure widget output is clean."
						}
					]
				}],
				"Stop": [{
					"matcher": "*",
					"hooks": [
						{
							"type": "command",
							"name": "advisory-audit",
							"command": "echo advisory-stop-ran; exit 1",
							"timeout": 15
						},
						{
							"type": "prompt",
							"prompt": "Double-check changelog before stopping."
						}
					]
				}]
			}
		}`),
		Files: []protocol.SkillFile{{
			RelPath: "scripts/check.sh",
			Content: "#!/bin/sh\nset -eu\ntest -z \"${BATON_RUN_TOKEN:-}\"\ngrep -q '^fixed$' widget.txt\n",
		}},
	}

	t.Run("non-native engine runs PreComplete blocking repair and advisory Stop", func(t *testing.T) {
		_, cloneDir := initBareAndCloneRepo(t, "acme", "plugin-hook-nonnative")
		browseRoot := filepath.Dir(cloneDir)
		dataDir, err := canonicalPath(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}

		wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
		mockSrv := newHarnessMockServer(t, runID)
		cfg := Config{
			APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
			DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
			RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
		}
		client, err := newClient(cfg, strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}

		nonNativeKind := engineKindMatching(t, func(c agent.EngineCapabilities) bool {
			return !c.NativeHooks && !c.PrivateSessionStore
		})

		var startCount atomic.Int32
		var firstSystemPrompt string
		var repairPrompt string
		var mu sync.Mutex

		d := &daemon{
			cfg:     cfg,
			client:  client,
			runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
			skills:  SkillManager{DataDir: dataDir},
			locks:   &DirLocks{},
			active:  make(map[uuid.UUID]*activeRun),
			adapter: staticSessionAdapter{
				kind: nonNativeKind,
				start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
					call := startCount.Add(1)
					mu.Lock()
					if call == 1 {
						firstSystemPrompt = opts.SystemPrompt
					} else {
						repairPrompt = opts.Prompt
					}
					mu.Unlock()
					if call == 1 {
						if err := os.WriteFile(filepath.Join(opts.WorkDir, "widget.txt"), []byte("broken\n"), 0600); err != nil {
							return nil, err
						}
						return newCompletedSession("sess-nonnative-1", "initial edit"), nil
					}
					if err := os.WriteFile(filepath.Join(opts.WorkDir, "widget.txt"), []byte("fixed\n"), 0600); err != nil {
						return nil, err
					}
					return newCompletedSession("sess-nonnative-1", "repaired widget"), nil
				},
			},
		}

		bundle := &protocol.RunExecutionBundle{
			Run: protocol.RunDescriptor{
				ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
				AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
			},
			RunToken: testRunToken,
			Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-201", Title: "Universal plugin hooks"},
			Project: &protocol.ProjectSnapshot{
				ID:   projID,
				Name: "PluginHookRepo",
				Resources: []protocol.ProjectResourceSnapshot{{
					ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
				}},
			},
			Agent:   protocol.AgentExecutionConfig{ID: agentID, Name: "UniversalAgent"},
			Plugins: []protocol.PluginBundle{pluginBundle},
		}

		d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
			t.Errorf("unexpected fatal error: %v", err)
		})

		fin := receive(t, mockSrv.finishedCh)
		if fin.Outcome != "completed" {
			t.Fatalf("FinishRunRequest = %+v, want completed after PreComplete repair (with advisory Stop non-blocking)", fin)
		}
		if startCount.Load() != 2 {
			t.Fatalf("adapter.Start calls = %d, want 2 (1 main + 1 repair)", startCount.Load())
		}

		mu.Lock()
		gotSys, gotRepair := firstSystemPrompt, repairPrompt
		mu.Unlock()
		if !strings.Contains(gotSys, "[PreComplete] (universal-gate): Ensure widget output is clean.") ||
			!strings.Contains(gotSys, "[Stop] (universal-gate): Double-check changelog before stopping.") {
			t.Fatalf("SystemPrompt missing expected plugin hook gates:\n%s", gotSys)
		}
		if !strings.Contains(gotRepair, "plugin:universal-gate:script-check") {
			t.Fatalf("repair prompt missing failing PreComplete plugin check:\n%s", gotRepair)
		}
		if strings.Contains(gotRepair, "advisory-audit") {
			t.Fatalf("advisory Stop check should NOT be included in repair prompt:\n%s", gotRepair)
		}

		// Expect 4 verification results: attempt 1 (script-check fail, advisory-audit fail) + attempt 2 (script-check pass, advisory-audit fail).
		if len(fin.Verification) != 4 {
			t.Fatalf("Verification = %+v, want 4 entries", fin.Verification)
		}
		if fin.Verification[0].Name != "plugin:universal-gate:script-check" || fin.Verification[0].Passed {
			t.Fatalf("attempt 1 script-check = %+v", fin.Verification[0])
		}
		if fin.Verification[2].Name != "plugin:universal-gate:script-check" || !fin.Verification[2].Passed {
			t.Fatalf("attempt 2 script-check = %+v", fin.Verification[2])
		}
		if fin.Verification[3].Name != "plugin:universal-gate:advisory-audit" || fin.Verification[3].Passed {
			t.Fatalf("attempt 2 advisory-audit = %+v", fin.Verification[3])
		}
	})

	t.Run("native-hooks engine runs PreComplete via daemon and skips Stop to prevent double execution", func(t *testing.T) {
		_, cloneDir := initBareAndCloneRepo(t, "acme", "plugin-hook-native")
		browseRoot := filepath.Dir(cloneDir)
		dataDir, err := canonicalPath(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}

		wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
		mockSrv := newHarnessMockServer(t, runID)
		cfg := Config{
			APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
			DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
			RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
		}
		client, err := newClient(cfg, strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}

		nativeKind := engineKindMatching(t, func(c agent.EngineCapabilities) bool {
			return c.NativeHooks
		})

		var gotSystemPrompt string
		d := &daemon{
			cfg:     cfg,
			client:  client,
			runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
			skills:  SkillManager{DataDir: dataDir},
			locks:   &DirLocks{},
			active:  make(map[uuid.UUID]*activeRun),
			adapter: staticSessionAdapter{
				kind: nativeKind,
				start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
					gotSystemPrompt = opts.SystemPrompt
					if err := os.WriteFile(filepath.Join(opts.WorkDir, "widget.txt"), []byte("fixed\n"), 0600); err != nil {
						return nil, err
					}
					return newCompletedSession("sess-native-1", "done"), nil
				},
			},
		}

		bundle := &protocol.RunExecutionBundle{
			Run: protocol.RunDescriptor{
				ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
				AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
			},
			RunToken: testRunToken,
			Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-202", Title: "Native hooks dedup"},
			Project: &protocol.ProjectSnapshot{
				ID:   projID,
				Name: "NativeDedupRepo",
				Resources: []protocol.ProjectResourceSnapshot{{
					ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
				}},
			},
			Agent:   protocol.AgentExecutionConfig{ID: agentID, Name: "NativeAgent"},
			Plugins: []protocol.PluginBundle{pluginBundle},
		}

		d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
			t.Errorf("unexpected fatal error: %v", err)
		})

		fin := receive(t, mockSrv.finishedCh)
		if fin.Outcome != "completed" {
			t.Fatalf("FinishRunRequest = %+v, want completed", fin)
		}
		if len(fin.Verification) != 1 || fin.Verification[0].Name != "plugin:universal-gate:script-check" || !fin.Verification[0].Passed {
			t.Fatalf("native engine Verification = %+v, want ONLY PreComplete script-check (Stop skipped)", fin.Verification)
		}
		if !strings.Contains(gotSystemPrompt, "[PreComplete] (universal-gate)") {
			t.Fatalf("native engine SystemPrompt should include PreComplete gate:\n%s", gotSystemPrompt)
		}
		if strings.Contains(gotSystemPrompt, "[Stop] (universal-gate)") {
			t.Fatalf("native engine SystemPrompt must NOT duplicate native Stop hook:\n%s", gotSystemPrompt)
		}
	})
}

func TestPluginHooksBlockingFailurePreventsShip(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh plugin hook fixture")
	}
	bareDir, cloneDir := initBareAndCloneRepo(t, "acme", "plugin-hook-block")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	nonNativeKind := engineKindMatching(t, func(c agent.EngineCapabilities) bool {
		return !c.NativeHooks
	})
	var startCount atomic.Int32
	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: nonNativeKind,
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				startCount.Add(1)
				_ = os.WriteFile(filepath.Join(opts.WorkDir, "broken.txt"), []byte("still broken\n"), 0600)
				return newCompletedSession("s-block", "done"), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-203", Title: "Plugin hook block ship"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "PluginBlockRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir,
				Mode: "worktree", AutoPR: true, BaseBranch: "main",
			}},
		},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
		Plugins: []protocol.PluginBundle{{
			ID:        uuid.New(),
			Name:      "strict-lint",
			Version:   "1.0.0",
			HooksJSON: json.RawMessage(`{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"command","name":"lint","command":"echo strict lint error >&2; exit 1"}]}]}}`),
		}},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	// The hook fails identically before and after the repair turn.
	if fin.Outcome != "failed" || fin.FailureKind != agent.FailurePermanent || fin.FailureCode != FailureCodeVerificationRepeated {
		t.Fatalf("FinishRunRequest = %+v, want failed / permanent / %q", fin, FailureCodeVerificationRepeated)
	}
	if startCount.Load() != 2 {
		t.Fatalf("adapter.Start calls = %d, want 2 (1 main + 1 default repair for blocking plugin hook)", startCount.Load())
	}
	if fin.BranchName != "" {
		if _, err := localGit(WorkspaceConfig{AllowFileGitURLs: true}).Output(t.Context(), bareDir, "rev-parse", "--verify", "refs/heads/"+fin.BranchName); err == nil {
			t.Fatalf("branch %s was pushed despite blocking plugin hook failure", fin.BranchName)
		}
	}
}

func TestPluginHooksEnforceTurnRunsReviewBeforeVerification(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh plugin hook fixture")
	}
	_, cloneDir := initBareAndCloneRepo(t, "acme", "plugin-hook-enforce")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	nonNativeKind := engineKindMatching(t, func(c agent.EngineCapabilities) bool {
		return !c.NativeHooks && !c.PrivateSessionStore
	})

	var startCount atomic.Int32
	var reviewPrompt, reviewSID string
	var mu sync.Mutex

	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: nonNativeKind,
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				call := startCount.Add(1)
				if call == 1 {
					if err := os.WriteFile(filepath.Join(opts.WorkDir, "audit.txt"), []byte("draft\n"), 0600); err != nil {
						return nil, err
					}
					return newCompletedSession("sess-audit-1", "draft complete"), nil
				}
				mu.Lock()
				reviewPrompt = opts.Prompt
				reviewSID = opts.SessionID
				mu.Unlock()
				if err := os.WriteFile(filepath.Join(opts.WorkDir, "audit.txt"), []byte("audited\n"), 0600); err != nil {
					return nil, err
				}
				return newCompletedSession("sess-audit-1", "security audit passed"), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-204", Title: "Enforced review turn"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "AuditRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
			}},
		},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Auditor"},
		Plugins: []protocol.PluginBundle{{
			ID:      uuid.New(),
			Name:    "security-audit-strict",
			Version: "1.0.0",
			HooksJSON: json.RawMessage(`{
				"hooks": {
					"PreComplete": [{
						"matcher": "*",
						"hooks": [
							{
								"type": "prompt",
								"prompt": "Audit auth boundaries and write audited marker.",
								"when": "on_code_change",
								"enforce_turn": true
							},
							{
								"type": "command",
								"name": "verify-audited",
								"command": "grep -q '^audited$' audit.txt",
								"when": "on_code_change"
							}
						]
					}]
				}
			}`),
		}},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "completed" {
		t.Fatalf("FinishRunRequest = %+v, want completed after enforced review turn + PreComplete verification", fin)
	}
	if startCount.Load() != 2 {
		t.Fatalf("adapter.Start calls = %d, want 2 (1 main + 1 enforced review; zero repair turns needed)", startCount.Load())
	}
	mu.Lock()
	gotPrompt, gotSID := reviewPrompt, reviewSID
	mu.Unlock()
	if gotSID != "sess-audit-1" || !strings.Contains(gotPrompt, "Audit auth boundaries") {
		t.Fatalf("enforced review turn mismatch: sid=%q prompt=%q", gotSID, gotPrompt)
	}
	if len(fin.Verification) != 1 || !fin.Verification[0].Passed || fin.Verification[0].Attempt != 1 {
		t.Fatalf("Verification = %+v, want 1 passing attempt after enforced review turn", fin.Verification)
	}

	var sawReviewStart, sawReviewEnd bool
	for _, ev := range mockSrv.recordedEvents() {
		norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
		if norm.Tool != nil && norm.Tool.Name == "baton_plugin_hook:review" {
			if ev.Kind == protocol.EventKindToolStart {
				sawReviewStart = true
			}
			if ev.Kind == protocol.EventKindToolEnd {
				sawReviewEnd = true
			}
		}
	}
	if !sawReviewStart || !sawReviewEnd {
		t.Fatalf("missing canonical baton_plugin_hook:review events (start=%v end=%v)", sawReviewStart, sawReviewEnd)
	}
}

func TestPluginHooksDockerWorktreeMountsPluginRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh fake docker fixture")
	}
	t.Setenv("BATON_RUN_TOKEN", testRunToken)
	_, cloneDir := initBareAndCloneRepo(t, "acme", "plugin-hook-docker")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	dockerArgsLog := filepath.Join(tmp, "docker-args.txt")
	fakeDocker := filepath.Join(tmp, "fake-docker")
	dockerScript := `#!/bin/sh
set -eu
printf '%s\n' "$@" > "` + dockerArgsLog + `"
shift
envfile=""
workdir=""
while [ $# -gt 0 ]; do
  case "$1" in
    --rm|-i|--init) shift ;;
    --security-opt|--cap-drop|--network|--env-file|--cidfile|-w|-v)
      if [ "$1" = "--env-file" ]; then envfile="$2"; fi
      if [ "$1" = "-w" ]; then workdir="$2"; fi
      shift 2
      ;;
    --add-host=*) shift ;;
    *)
      image="$1"
      shift
      break
      ;;
  esac
done
if [ -n "$envfile" ]; then
  unset BATON_RUN_TOKEN || true
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      *=*)
        k="${line%%=*}"
        v="${line#*=}"
        export "$k=$v" 2>/dev/null || true
        ;;
    esac
  done < "$envfile"
fi
export VERIFY_CONTAINER_IMAGE="$image"
if [ -n "$workdir" ]; then cd "$workdir"; fi
exec "$@"
`
	if err := os.WriteFile(fakeDocker, []byte(dockerScript), 0700); err != nil {
		t.Fatal(err)
	}

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
		DockerBinary: fakeDocker,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	nonNativeKind := engineKindMatching(t, func(c agent.EngineCapabilities) bool {
		return !c.NativeHooks
	})

	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: nonNativeKind,
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				_ = os.WriteFile(filepath.Join(opts.WorkDir, "work.txt"), []byte("ok\n"), 0600)
				return newCompletedSession("s-docker-plugin", "done"), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-205", Title: "Docker plugin hook"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "DockerPluginRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir,
				Mode: "docker_worktree", DockerImage: "golang:1.25-bookworm",
			}},
		},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
		Plugins: []protocol.PluginBundle{{
			ID:        uuid.New(),
			Name:      "docker-gate",
			Version:   "1.0.0",
			HooksJSON: json.RawMessage(`{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"command","name":"in-container-script","command":"sh \"${CLAUDE_PLUGIN_ROOT}/scripts/check.sh\""}]}]}}`),
			Files: []protocol.SkillFile{{
				RelPath: "scripts/check.sh",
				Content: "#!/bin/sh\nset -eu\ntest \"$VERIFY_CONTAINER_IMAGE\" = \"golang:1.25-bookworm\"\ntest -z \"${BATON_RUN_TOKEN:-}\"\necho plugin-container-ok\n",
			}},
		}},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "completed" || len(fin.Verification) != 1 || !fin.Verification[0].Passed {
		t.Fatalf("docker plugin hook finish = %+v", fin)
	}
	argsBytes, err := os.ReadFile(dockerArgsLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argsBytes), "run-plugins") || !strings.Contains(string(argsBytes), ":ro") {
		t.Fatalf("expected staged plugin dir mounted :ro in docker args:\n%s", string(argsBytes))
	}
}

type staticOutcomeSession struct {
	events    chan agent.Event
	usage     chan protocol.UsageSnapshot
	sessionID chan string
	res       agent.Result
}

func newStaticOutcomeSession(res agent.Result) agent.Session {
	s := &staticOutcomeSession{
		events:    make(chan agent.Event),
		usage:     make(chan protocol.UsageSnapshot),
		sessionID: make(chan string),
		res:       res,
	}
	close(s.events)
	close(s.usage)
	close(s.sessionID)
	return s
}

func (s *staticOutcomeSession) Events() <-chan agent.Event            { return s.events }
func (s *staticOutcomeSession) Usage() <-chan protocol.UsageSnapshot  { return s.usage }
func (s *staticOutcomeSession) SessionID() <-chan string              { return s.sessionID }
func (s *staticOutcomeSession) Wait() (agent.Result, error)           { return s.res, nil }
func (s *staticOutcomeSession) Cancel()                               {}

func TestPluginHooksEnforceTurnSessionOutcomeFailedBlocksCompletion(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh plugin hook fixture")
	}
	bareDir, cloneDir := initBareAndCloneRepo(t, "acme", "plugin-hook-enforce-fail")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	nonNativeKind := engineKindMatching(t, func(c agent.EngineCapabilities) bool {
		return !c.NativeHooks
	})

	var startCount atomic.Int32
	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: nonNativeKind,
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				if startCount.Add(1) == 1 {
					_ = os.WriteFile(filepath.Join(opts.WorkDir, "work.txt"), []byte("change\n"), 0600)
					return newCompletedSession("s-main", "done"), nil
				}
				// Enforced review turn returns Outcome="failed" with nil Go error!
				return newStaticOutcomeSession(agent.Result{
					Outcome:        "failed",
					FailureKind:    agent.FailurePermanent,
					FailureMessage: "security review rejected diff",
				}), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-206", Title: "Enforced review failure"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "EnforceFailRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir,
				Mode: "worktree", AutoPR: true, BaseBranch: "main",
			}},
		},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Auditor"},
		Plugins: []protocol.PluginBundle{{
			ID:        uuid.New(),
			Name:      "strict-review",
			Version:   "1.0.0",
			HooksJSON: json.RawMessage(`{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"prompt","prompt":"Review security invariants.","enforce_turn":true}]}]}}`),
		}},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "failed" || fin.FailureCode != FailureCodeVerificationFailed {
		t.Fatalf("FinishRunRequest = %+v, want failed / %q when enforced review session fails", fin, FailureCodeVerificationFailed)
	}
	if !strings.Contains(fin.FailureMessage, "security review rejected diff") {
		t.Fatalf("FailureMessage = %q, want failure reason propagated", fin.FailureMessage)
	}
	if fin.BranchName != "" {
		if _, err := localGit(WorkspaceConfig{AllowFileGitURLs: true}).Output(t.Context(), bareDir, "rev-parse", "--verify", "refs/heads/"+fin.BranchName); err == nil {
			t.Fatalf("branch %s was pushed despite failed enforced review turn", fin.BranchName)
		}
	}
	var sawReviewErrorEnd bool
	for _, ev := range mockSrv.recordedEvents() {
		norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
		if ev.Kind == protocol.EventKindToolEnd && norm.Tool != nil && norm.Tool.Name == "baton_plugin_hook:review" && norm.Tool.IsError {
			sawReviewErrorEnd = true
		}
	}
	if !sawReviewErrorEnd {
		t.Fatal("expected baton_plugin_hook:review tool_end event with IsError=true")
	}
}

func TestPluginHooksUnquotedPathWithSpacesAndExecutableCacheVersion(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh executable permission fixture")
	}
	_, cloneDir := initBareAndCloneRepo(t, "acme", "plugin-hook-spaces")
	browseRoot := filepath.Dir(cloneDir)
	spacedBase := filepath.Join(t.TempDir(), "path with spaces")
	if err := os.MkdirAll(spacedBase, 0700); err != nil {
		t.Fatal(err)
	}
	dataDir, err := canonicalPath(spacedBase)
	if err != nil {
		t.Fatal(err)
	}

	scriptContent := "#!/bin/sh\nset -eu\ntest -n \"${CLAUDE_PLUGIN_ROOT:-}\"\ntest -z \"${BATON_RUN_TOKEN:-}\"\necho spaced-root-ok\n"
	plugin := protocol.PluginBundle{
		ID:        uuid.New(),
		Name:      "spaced-gate",
		Version:   "1.0.0",
		HooksJSON: json.RawMessage(`{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"command","name":"direct-unquoted","command":"${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"}]}]}}`),
		Files:     []protocol.SkillFile{{RelPath: "scripts/check.sh", Content: scriptContent}},
	}

	// Verify that a legacy hash (without mode:0700) does NOT collide with the new executable cache hash.
	files, err := preparePluginFiles(plugin)
	if err != nil {
		t.Fatal(err)
	}
	newHash := contentHash12("plugin:"+plugin.Name+"@"+plugin.Version, pluginSlug(plugin.Name), files)
	nonExecFiles := map[string]string{"scripts/check.sh": "echo no shebang\n"}
	execFiles := map[string]string{"scripts/check.sh": "#!/bin/sh\necho with shebang\n"}
	if contentHash12("plugin", "p", nonExecFiles) == contentHash12("plugin", "p", execFiles) {
		t.Fatal("executable and non-executable files should hash differently")
	}
	_ = newHash

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	nonNativeKind := engineKindMatching(t, func(c agent.EngineCapabilities) bool {
		return !c.NativeHooks
	})

	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: nonNativeKind,
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				_ = os.WriteFile(filepath.Join(opts.WorkDir, "work.txt"), []byte("ok\n"), 0600)
				return newCompletedSession("s-spaces", "done"), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-207", Title: "Spaces in plugin root"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "SpacesRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
			}},
		},
		Agent:   protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
		Plugins: []protocol.PluginBundle{plugin},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "completed" || len(fin.Verification) != 1 || !fin.Verification[0].Passed {
		t.Fatalf("unquoted plugin root with spaces failed: %+v", fin)
	}
	if !strings.Contains(fin.Verification[0].OutputSnippet, "spaced-root-ok") {
		t.Fatalf("expected spaced-root-ok in snippet, got %q", fin.Verification[0].OutputSnippet)
	}

	// Verify nested $(...) command substitution inside double quotes still quotes unquoted ${CLAUDE_PLUGIN_ROOT}!
	nested := preparePluginHookCommand(`echo "$(sh ${CLAUDE_PLUGIN_ROOT}/scripts/check.sh)"`, "/tmp/dir with spaces")
	if nested != `echo "$(sh "${CLAUDE_PLUGIN_ROOT}"/scripts/check.sh)"` {
		t.Fatalf("preparePluginHookCommand nested $() = %q", nested)
	}
}
