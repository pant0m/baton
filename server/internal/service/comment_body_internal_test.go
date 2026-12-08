package service

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipSystemCommentBody(t *testing.T) {
	t.Parallel()
	if got := clipSystemCommentBody("Short answer"); got != "Short answer" {
		t.Fatalf("short body = %q", got)
	}
	got := clipSystemCommentBody(strings.Repeat("界", CommentBodyMaxChars+100))
	if n := utf8.RuneCountInString(got); n != CommentBodyMaxChars || !strings.HasSuffix(got, commentTruncatedMarker) {
		t.Fatalf("clipped body has %d characters, suffix %q", n, got[len(got)-len(commentTruncatedMarker):])
	}
	if _, err := validateIssueCommentBody(got); err != nil {
		t.Fatalf("clipped body fails validation: %v", err)
	}
}
