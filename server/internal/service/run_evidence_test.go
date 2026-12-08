package service

import (
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

func TestRunEvidenceLevelMatrix(t *testing.T) {
	t.Parallel()
	passed := protocol.VerificationCheckResult{Name: "unit", Passed: true, Attempt: 1}
	failed := protocol.VerificationCheckResult{Name: "unit", Passed: false, ExitCode: 1, Attempt: 1}
	lint := protocol.VerificationCheckResult{Name: "lint", Passed: true, Attempt: 1}
	cases := []struct {
		name   string
		in     RunEvidenceInput
		level  string
		checks int
	}{
		{"chat runs have no level", RunEvidenceInput{Chat: true, Status: "completed"}, "", 0},
		{"unfinished runs have no level", RunEvidenceInput{Status: "running"}, "", 0},
		{"cancelled runs have no level", RunEvidenceInput{Status: "cancelled", Verification: []protocol.VerificationCheckResult{passed}}, "", 0},
		{"other failures have no level", RunEvidenceInput{Status: "failed", FailureMessage: runBudgetExceeded}, "", 0},
		{"blocking check failure", RunEvidenceInput{Status: "failed", FailureMessage: runVerificationFailed, Verification: []protocol.VerificationCheckResult{failed}}, RunEvidenceCheckFailed, 0},
		{"repeated check failure", RunEvidenceInput{Status: "failed", FailureMessage: runVerificationRepeated, Verification: []protocol.VerificationCheckResult{failed}}, RunEvidenceCheckFailed, 0},
		{"missing required evidence has no level", RunEvidenceInput{Status: "failed", FailureMessage: runVerificationMissing}, "", 0},
		{"passed checks", RunEvidenceInput{Status: "completed", IsolatedWorkdir: true, Produced: true, Verification: []protocol.VerificationCheckResult{passed, lint}}, RunEvidenceChecked, 2},
		{"repaired check counts once", RunEvidenceInput{Status: "completed", Produced: true, Verification: []protocol.VerificationCheckResult{failed, {Name: "unit", Passed: true, Attempt: 2}}}, RunEvidenceChecked, 1},
		{"advisory failures only", RunEvidenceInput{Status: "completed", Produced: true, Verification: []protocol.VerificationCheckResult{failed}}, RunEvidenceSelfReported, 0},
		{"no checks", RunEvidenceInput{Status: "completed", IsolatedWorkdir: true, Produced: true}, RunEvidenceSelfReported, 0},
		{"no checks without isolated workdir", RunEvidenceInput{Status: "completed"}, RunEvidenceSelfReported, 0},
		{"nothing produced in isolated workdir", RunEvidenceInput{Status: "completed", IsolatedWorkdir: true}, RunEvidenceNoChange, 0},
		{"passing checks on an untouched worktree are still no change", RunEvidenceInput{Status: "completed", IsolatedWorkdir: true, Verification: []protocol.VerificationCheckResult{passed}}, RunEvidenceNoChange, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			level, checks := RunEvidenceLevel(tc.in)
			if level != tc.level || checks != tc.checks {
				t.Fatalf("RunEvidenceLevel() = %q, %d; want %q, %d", level, checks, tc.level, tc.checks)
			}
		})
	}
}

func TestTDDGateTemplateSaysWhatItEnforces(t *testing.T) {
	t.Parallel()
	tpl, ok := findPluginTemplate("tdd-verification-gate")
	if !ok {
		t.Fatal("template missing")
	}
	en, zh := tpl.Localized["en"].Description, tpl.Localized["zh-CN"].Description
	if !strings.Contains(en, "check command (the project's or the issue's)") || !strings.Contains(en, "fail") ||
		!strings.Contains(zh, "检查命令（项目的或任务的）") || !strings.Contains(zh, "失败") || tpl.Description != zh {
		t.Fatalf("descriptions do not state the enforced rule: en=%q zh=%q default=%q", en, zh, tpl.Description)
	}
	if !strings.Contains(runVerificationMissing, "check command (the project's or the issue's)") {
		t.Fatalf("runVerificationMissing = %q, want project or issue check command wording", runVerificationMissing)
	}
	if strings.Contains(en, "requires passing tests") {
		t.Fatalf("english description still promises tests the plugin does not run: %q", en)
	}
	if !strings.Contains(string(tpl.HooksJSON), `"type":"check","name":"tests"`) || strings.Contains(string(tpl.HooksJSON), `"command"`) {
		t.Fatalf("hooks = %s, want a named check without a command", tpl.HooksJSON)
	}
}
