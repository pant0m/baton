package service

import (
	"strings"
	"testing"

	db "baton/server/pkg/db/generated"
)

func TestLegacyReturnRetainsDeletedLineComments(t *testing.T) {
	t.Parallel()
	deleted := db.ReviewLineComment{FilePath: "old.go", LineSide: "old", LineNumber: 3, Body: "Keep historical details", CodeSnippet: "deleted source"}
	live := db.ReviewLineComment{FilePath: "new.go", LineSide: "new", LineNumber: 8, Body: "Fix live code"}
	legacy := "Fix tests\n\n" + formatReviewLineCommentsMarkdown([]db.ReviewLineComment{deleted, live})
	for _, remaining := range [][]db.ReviewLineComment{nil, {live}, {deleted, live}} {
		feedback := composeReviewFeedback(legacy, remaining)
		for _, text := range []string{deleted.Body, deleted.CodeSnippet, live.Body, "Fix tests"} {
			if n := strings.Count(feedback, text); n != 1 {
				t.Errorf("%q appears %d times with %d surviving comments", text, n, len(remaining))
			}
		}
	}
	authored := "### Inline Code Review Comments\nThis is an ordinary paragraph."
	if got := normalizeReviewReason(authored, nil); got != authored {
		t.Fatalf("changed authored text: %q", got)
	}
}

func TestAuthoredMarkdownRoundTrip(t *testing.T) {
	t.Parallel()
	authored := "### Inline Code Review Comments\n- `[file.go:L3]` (new): This heading is part of my rationale."
	copy := db.ReviewLineComment{FilePath: "file.go", LineSide: "new", LineNumber: 3, Body: "This heading is part of my rationale."}
	if got := normalizeReviewReason(structuredReturnPrefix+authored, []db.ReviewLineComment{copy}); got != authored {
		t.Errorf("structured reason changed to %q", got)
	}
	if got := normalizeReviewReason(authored, nil); got != authored {
		t.Errorf("reason changed to %q", got)
	}
}
func TestTruncatedLegacyTail(t *testing.T) {
	t.Parallel()
	var all []db.ReviewLineComment
	for i := range 12 {
		body := strings.Repeat("x", 2100)
		if i == 11 {
			body = "unique marker for tail comment " + body + strings.Repeat("y", 2000) + "end of tail"
		}
		all = append(all, db.ReviewLineComment{FilePath: "file.go", LineSide: "new", LineNumber: int32(i + 1), Body: body})
	}
	old := formatLegacyReviewLineComments(all)
	if !strings.Contains(old, "unique marker for tail comment") || len(old) != 24<<10 {
		t.Fatalf("wrong fixture, length=%d", len(old))
	}
	got := composeReviewFeedback(old, all[1:])
	if !strings.Contains(got, "end of tail") {
		t.Error("missing the full surviving tail")
	}
	if n := strings.Count(got, "unique marker for tail comment"); n != 1 {
		t.Errorf("truncated surviving comment appears %d times", n)
	}
}
