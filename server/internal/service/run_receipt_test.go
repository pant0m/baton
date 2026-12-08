package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestBuildRunContextReceiptOmitsSecrets(t *testing.T) {
	t.Parallel()
	recordedAt := time.Date(2026, 11, 27, 4, 0, 0, 0, time.UTC)
	projectID, repoID, localID, squadID, skillID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	secrets := []string{
		"run-token-secret", "super-secret-val-123", "arg-secret-456", "mcp-secret-789", "mcp-env-secret",
		"/opt/mcp-command-secret", "mcp-arg-secret", "https://user:pass@mcp.example.test", "https://tok@example.com/r.git",
		"/Users/someone/private", "machine-secret-id", "agent instruction text", "step instruction text",
		"squad instruction text", "skill body text", "skill file text", "input body text", "issue description text",
	}
	round := uuid.New()
	bundle := &protocol.RunExecutionBundle{
		ChildDeliveries: []string{skillID.String()}, SynthesisSequence: 2,
		Run:      protocol.RunDescriptor{RunMode: "rpc", SessionID: "session-1"},
		RunToken: secrets[0],
		Issue: protocol.IssueSnapshot{ID: uuid.New(), Identifier: "BAT-7", Title: "Title", Description: secrets[17],
			StatusKey: "todo", Priority: "urgent", ReviewRoundID: round, ReviewRoundIDs: []string{round.String()}},
		Project: &protocol.ProjectSnapshot{ID: projectID, Name: "Project", Resources: []protocol.ProjectResourceSnapshot{
			{ID: repoID, Kind: "repository", Label: "Source", URL: secrets[8], GitRef: "main"},
			{ID: localID, Kind: "local_directory", Label: "Local", MachineID: secrets[10], Path: secrets[9], Mode: "worktree"},
		}},
		Agent: protocol.AgentExecutionConfig{Instructions: secrets[11], Model: "model-x", ThinkingLevel: "high",
			EnvVars: map[string]string{"SECRET_API_KEY": secrets[1], "A_KEY": "x"}, CustomArgs: []string{"--token=" + secrets[2]}},
		Skills: []protocol.SkillBundle{{ID: skillID, Name: "review", Content: secrets[14],
			Files: []protocol.SkillFileBundle{{RelPath: "a.md", Content: secrets[15]}}}},
		WorkspaceMCPServers: []protocol.MCPServerConfig{{Name: "shared", Transport: "stdio", Command: secrets[5],
			Args: []string{secrets[6]}, Env: map[string]string{"Z": secrets[4], "B": secrets[4]}}},
		AgentPrivateMCPServers: []protocol.MCPServerConfig{{Name: "private", Transport: "http", URL: secrets[7],
			Headers: map[string]string{"Authorization": "Bearer " + secrets[3]}}},
		WorkflowStep: &protocol.WorkflowStepSnapshot{StatusKey: "review", Instructions: secrets[12], NextStatusKey: "done"},
		Squad: &protocol.SquadBriefingSnapshot{ID: squadID, Name: "Squad", Mode: "direct_handoff", Role: "member", IsGuest: true,
			Instructions: secrets[13], Members: []protocol.SquadMemberSnapshot{{Name: "a"}, {Name: "b"}, {Name: "c"}}},
		Inputs: []protocol.RunInputSnapshot{{Body: "truncated notice"}, {ID: uuid.New(), Body: secrets[16]}, {ID: uuid.New(), Body: "x"}},
	}
	receipt := buildRunContextReceipt(bundle, recordedAt)
	encoded, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("receipt contains %q", secret)
		}
	}
	want := protocol.RunContextReceipt{
		ChildDeliveries: []string{skillID.String()}, SynthesisSequence: 2,
		RecordedAt: recordedAt,
		Execution: protocol.RunContextExecution{RunMode: "rpc", Model: "model-x", ThinkingLevel: "high", HasInstructions: true,
			SessionRequested: true, CustomArgsCount: 1, EnvVarKeys: []string{"A_KEY", "SECRET_API_KEY"}},
		Issue: &protocol.RunContextIssue{ReviewRoundID: round.String(), ReviewRoundIDs: []string{round.String()}, SpecSHA: claimedIssueSpecSHA(bundle.Issue), Identifier: "BAT-7", Title: "Title", StatusKey: "todo", Priority: "urgent"},
		Project: &protocol.RunContextProject{ID: projectID, Name: "Project", Resources: []protocol.RunContextProjectResource{
			{ID: repoID, Kind: "repository", Label: "Source"}, {ID: localID, Kind: "local_directory", Label: "Local", Mode: "worktree"},
		}},
		WorkflowStep: &protocol.RunContextWorkflowStep{StatusKey: "review", HasInstructions: true, NextStatusKey: "done"},
		Squad: &protocol.RunContextSquad{ID: squadID, Name: "Squad", Mode: "direct_handoff", Role: "member", IsGuest: true,
			HasInstructions: true, MemberCount: 3},
		Skills: []protocol.RunContextSkill{{ID: skillID, Name: "review", FileCount: 1}},
		MCPServers: []protocol.RunContextMCPServer{
			{Name: "shared", Scope: "workspace", Transport: "stdio", EnvKeys: []string{"B", "Z"}, HeaderKeys: []string{}},
			{Name: "private", Scope: "agent_private", Transport: "http", EnvKeys: []string{}, HeaderKeys: []string{"Authorization"}},
		},
		BundledInputsCount: 2, InputsTruncated: true,
	}
	wantJSON, _ := json.Marshal(want)
	if string(encoded) != string(wantJSON) {
		t.Fatalf("receipt mismatch:\ngot  %s\nwant %s", encoded, wantJSON)
	}

	empty, err := json.Marshal(buildRunContextReceipt(&protocol.RunExecutionBundle{}, recordedAt))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"env_var_keys":[]`, `"skills":[]`, `"mcp_servers":[]`, `"issue":null`, `"project":null`,
		`"workflow_step":null`, `"squad":null`, `"daemon_ack":null`} {
		if !strings.Contains(string(empty), field) {
			t.Fatalf("empty receipt %s lacks %s", empty, field)
		}
	}
}

func TestValidateRunContextAck(t *testing.T) {
	t.Parallel()
	for _, ack := range []protocol.RunContextAck{
		{WorkspaceStrategy: "scratch"}, {WorkspaceStrategy: "repo_worktree", StagedSkillCount: 1000},
		{WorkspaceStrategy: "local_in_place"}, {WorkspaceStrategy: "chat"},
		{WorkspaceStrategy: "local_worktree", WorktreeBranch: "baton/" + strings.Repeat("a", 250)},
	} {
		if err := validateRunContextAck(&ack); err != nil {
			t.Fatalf("valid ack %+v rejected: %v", ack, err)
		}
	}
	for field, ack := range map[string]protocol.RunContextAck{
		"context_ack.workspace_strategy": {WorkspaceStrategy: ""},
		"context_ack.staged_skill_count": {WorkspaceStrategy: "scratch", StagedSkillCount: -1},
		"context_ack.worktree_branch":    {WorkspaceStrategy: "local_worktree", WorktreeBranch: "a\x00b"},
	} {
		err := validateRunContextAck(&ack)
		if v, ok := err.(ErrValidation); !ok || v.Field != field {
			t.Fatalf("ack %+v error = %v, want field %s", ack, err, field)
		}
	}
	for _, branch := range []string{strings.Repeat("a", 257), "bad\xffutf8", "tab\tbranch"} {
		if err := validateRunContextAck(&protocol.RunContextAck{WorkspaceStrategy: "local_worktree", WorktreeBranch: branch}); err == nil {
			t.Fatalf("branch %q accepted", branch)
		}
	}
	if err := validateRunContextAck(nil); err != nil {
		t.Fatal(err)
	}
}

func TestBuildRunContextReceiptIncludesSkillRefsAndBuiltinSkills(t *testing.T) {
	t.Parallel()
	recordedAt := time.Date(2026, 11, 27, 4, 0, 0, 0, time.UTC)
	wsSkillID := uuid.New()
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{RunMode: "rpc"},
		SkillRefs: []protocol.SkillRef{
			{ID: protocol.ChiefOfStaffSkillID, Name: protocol.ChiefOfStaffSkillName, Source: protocol.SkillSourceBuiltin, ContentHash: strings.Repeat("a", 64), SizeBytes: 1200, FileCount: 0},
			{ID: wsSkillID, Name: "deploy-check", Source: protocol.SkillSourceWorkspace, ContentHash: strings.Repeat("b", 64), SizeBytes: 340, FileCount: 2},
		},
		PlatformInstructions: &protocol.PlatformInstructions{
			SystemSection:   "secret-platform-system-text",
			ChatModeSection: "secret-platform-mode-text",
		},
	}
	receipt := buildRunContextReceipt(bundle, recordedAt)
	if len(receipt.Skills) != 2 ||
		receipt.Skills[0].ID != protocol.ChiefOfStaffSkillID || receipt.Skills[0].Name != protocol.ChiefOfStaffSkillName || receipt.Skills[0].FileCount != 0 ||
		receipt.Skills[1].ID != wsSkillID || receipt.Skills[1].Name != "deploy-check" || receipt.Skills[1].FileCount != 2 {
		t.Fatalf("receipt.Skills = %+v", receipt.Skills)
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-platform-system-text", "secret-platform-mode-text"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("receipt leaked %q", secret)
		}
	}
}

func TestBuildRunContextReceiptIncludesPreviousFailure(t *testing.T) {
	t.Parallel()
	recordedAt := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	prevRunID := uuid.New()
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{RunMode: "json"},
		PreviousFailure: &protocol.PreviousRunFailure{
			RunID:        prevRunID,
			Repeated:     true,
			Checks:       []protocol.VerificationCheckResult{{Name: "compile-gate", ExitCode: 2, OutputSnippet: "undefined: MissingSymbol", Source: protocol.VerificationSourceIssue}},
			ChangedFiles: []string{"main.go"},
		},
	}
	receipt := buildRunContextReceipt(bundle, recordedAt)
	if receipt.PreviousFailure == nil || receipt.PreviousFailure.RunID != prevRunID || !receipt.PreviousFailure.Repeated ||
		len(receipt.PreviousFailure.Checks) != 1 || receipt.PreviousFailure.Checks[0].Name != "compile-gate" ||
		len(receipt.PreviousFailure.ChangedFiles) != 1 || receipt.PreviousFailure.ChangedFiles[0] != "main.go" {
		t.Fatalf("receipt.PreviousFailure = %+v", receipt.PreviousFailure)
	}
}
