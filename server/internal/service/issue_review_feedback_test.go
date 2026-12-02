package service

import (
	"strings"
	"testing"

	db "baton/server/pkg/db/generated"
)

func TestLegacyReturnRetainsDeletedLineComments(t *testing.T) {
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
