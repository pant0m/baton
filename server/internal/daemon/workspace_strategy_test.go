package daemon

import (
	"net/url"
	"testing"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestPrepareWorkspaceReportsStrategy(t *testing.T) {
	t.Parallel()
	browse, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: data, BrowseRoot: browse, MachineID: "here", AllowFileGitURLs: true}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "first"}} {
		if _, err := workspaceGit(cfg).Output(t.Context(), "", append([]string{"-C", repo}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	chatID := uuid.New()
	for _, tc := range []struct {
		want   string
		bundle protocol.RunExecutionBundle
	}{
		{"scratch", protocol.RunExecutionBundle{Run: protocol.RunDescriptor{IssueID: uuid.New()}}},
		{"local_in_place", protocol.RunExecutionBundle{Run: protocol.RunDescriptor{IssueID: uuid.New()},
			Project: &protocol.ProjectSnapshot{ID: uuid.New(), Resources: []protocol.ProjectResourceSnapshot{
				{Kind: "local_directory", Path: browse, MachineID: "here", Mode: "in_place"},
			}}}},
		{"repo_worktree", protocol.RunExecutionBundle{Run: protocol.RunDescriptor{IssueID: uuid.New()},
			Project: &protocol.ProjectSnapshot{ID: uuid.New(), Resources: []protocol.ProjectResourceSnapshot{
				{Kind: "repository", URL: (&url.URL{Scheme: "file", Path: repo}).String(), GitRef: "main"},
			}}}},
		{"chat", protocol.RunExecutionBundle{Run: protocol.RunDescriptor{Scope: "chat", ChatID: &chatID},
			Chat: &protocol.ChatExecutionSnapshot{ID: chatID}}},
	} {
		var locks DirLocks
		work, release, err := prepareWorkspace(t.Context(), cfg, &locks, &tc.bundle)
		if err != nil {
			t.Fatalf("%s: %v", tc.want, err)
		}
		if work.strategy != tc.want {
			t.Errorf("strategy = %q, want %q", work.strategy, tc.want)
		}
		release()
	}
}
