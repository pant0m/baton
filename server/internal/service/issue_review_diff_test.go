package service_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestReviewDiffRoundComparisonMarksOnlyChangedFilesAndHandlesUnavailableCases(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	reviewer := createWorkspaceUser(t, f.q, "round-reviewer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	reviewerCtx := service.WithMemberActor(t.Context(), reviewer)
	owner := pgconv.UUID(reviewer)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	issue, err := f.issues.Create(ctx, f.ws, service.Actor{Type: "member", ID: f.owner}, service.IssueInput{
		OwnerID: &owner, Title: new("Multi-round diff"), Assignee: &agent, SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	type filePatch struct {
		file protocol.RunDiffFile
		text string
	}
	textPatch := func(path, line string) filePatch {
		return filePatch{
			file: protocol.RunDiffFile{Path: path, Status: "A", Additions: 1},
			text: "diff --git a/" + path + " b/" + path + "\nnew file mode 100644\n--- /dev/null\n+++ b/" + path + "\n@@ -0,0 +1 @@\n+" + line + "\n",
		}
	}
	binaryPatch := func(index string) filePatch {
		return filePatch{
			file: protocol.RunDiffFile{Path: "logo.bin", Status: "M", Binary: true},
			text: "diff --git a/logo.bin b/logo.bin\nindex 1234567.." + index + " 100644\nBinary files a/logo.bin and b/logo.bin differ\n",
		}
	}
	keep := textPatch("keep note.md", "same bytes")
	before := []filePatch{keep, textPatch("guide.md", "spacing"), textPatch("reverted.md", "previous-round-only"), binaryPatch("2345678")}
	after := []filePatch{
		binaryPatch("3456789"), textPatch("guide.md", "spacing "), textPatch("new.md", "new file"), keep,
		{
			file: protocol.RunDiffFile{Path: "新 note.md", Status: "R"},
			text: "diff --git a/old note.md \"b/\\346\\226\\260 note.md\"\nsimilarity index 100%\nrename from old note.md\nrename to \"\\346\\226\\260 note.md\"\n",
		},
	}

	for i, step := range []struct {
		name       string
		files      []filePatch
		cumulative bool
		truncated  bool
		changed    []string
	}{
		{name: "first delivery", files: before, cumulative: true},
		{name: "revised delivery", files: after, cumulative: true, changed: []string{"guide.md", "logo.bin", "new.md", "reverted.md", "新 note.md"}},
		{name: "identical patches", files: after, cumulative: true, changed: []string{}},
		{name: "truncated delivery", files: after, cumulative: true, truncated: true},
		{name: "truncated previous delivery", files: after, cumulative: true},
		{name: "per-run diff only", files: after},
		{name: "previous delivery had no cumulative diff", files: after, cumulative: true},
	} {
		bundle := f.claimCollaborationRun(t)
		f.startSteerable(t, bundle.Run.ID)
		principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
		if err != nil {
			t.Fatal(err)
		}
		runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
		if _, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: step.name}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
			t.Fatal(err)
		}
		req := protocol.UploadRunDiffRequest{
			RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Cumulative: step.cumulative, Truncated: step.truncated,
			BaseSHA: "aaaa111", HeadSHA: "bbbb222", BranchName: "baton/task", TargetBranch: "main",
		}
		for _, file := range step.files {
			req.Files = append(req.Files, file.file)
			req.PatchText += file.text
		}
		if _, err := f.runs.UploadDiff(ctx, f.ws, f.owner, bundle.Run.ID, req); err != nil {
			t.Fatal(err)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, f.finishRequest("completed", "")); err != nil {
			t.Fatal(err)
		}
		rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(rounds) != i+1 {
			t.Fatalf("%s: reviews = %v, err = %v", step.name, rounds, err)
		}
		reviewID := rounds[0].ID
		response, err := f.issues.GetReviewDiff(reviewerCtx, f.ws, issue.Identifier, reviewID)
		if err != nil || response.Diff == nil || response.Diff.Cumulative != step.cumulative {
			t.Fatalf("%s: diff = %v, err = %v", step.name, response.Diff, err)
		}
		wire, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			ChangedFiles []string `json:"changed_files"`
		}
		if err := json.Unmarshal(wire, &decoded); err != nil {
			t.Fatal(err)
		}
		if (decoded.ChangedFiles == nil) != (step.changed == nil) || !slices.Equal(decoded.ChangedFiles, step.changed) {
			t.Fatalf("%s: changed_files = %#v, want %#v", step.name, decoded.ChangedFiles, step.changed)
		}
		if i == 1 {
			if strings.Contains(string(wire), "previous-round-only") {
				t.Fatal("revised delivery exposed previous patch text")
			}
			previous, err := f.issues.GetReviewDiff(reviewerCtx, f.ws, issue.Identifier, rounds[1].ID)
			if err != nil || previous.Diff == nil || !strings.Contains(previous.Diff.PatchText, "previous-round-only") {
				t.Fatalf("original delivery diff was not retained: %v, err = %v", previous.Diff, err)
			}
		}
		if _, err := f.issues.DecideReview(reviewerCtx, f.ws, issue.Identifier, service.ReviewDecision{
			ID: reviewID, State: "returned", Reason: "Please revise " + step.name,
		}); err != nil {
			t.Fatal(err)
		}
	}
}
