package service

import "testing"

func TestWorktreeFailurePublicMessages(t *testing.T) {
	t.Parallel()
	for code, want := range map[string]string{
		"worktree_unresolved_conflict": "run failed (unresolved merge conflicts remain; worktree preserved on disk)",
		"worktree_branch_checked_out":  "run failed (the task branch is checked out elsewhere; switch that checkout to another branch and retry)",
	} {
		if got := PublicRunFailureMessage("failed", "permanent", failureMessageForCode(code)); got != want {
			t.Errorf("%s: got %q, want %q", code, got, want)
		}
	}
}
