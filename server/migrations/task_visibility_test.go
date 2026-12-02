package migrations_test

import (
	"os"
	"strings"
	"testing"
)

// Keep task disclosure checks inside the SQL statement, before ordering and limiting.
func TestTaskDisclosureUsesMemberVisibleIssues(t *testing.T) {
	for file, names := range map[string][]string{"inbox.sql": {"CreateInboxItem", "ListInboxItems", "ListArchivedInboxItems", "ListSnoozedInboxItems", "CountUnreadInboxItems", "GetInboxItemEnriched"}, "issue_reviews.sql": {"ListMyPendingReviews", "ReplaceDepartedReviewers"}} {
		raw, err := os.ReadFile("../pkg/db/queries/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			_, rest, ok := strings.Cut(string(raw), "-- name: "+name+" ")
			stmt, _, _ := strings.Cut(rest, "-- name:")
			if !ok || !(strings.Contains(stmt, "member_visible_issues") || strings.Contains(stmt, "visible_inbox_items")) {
				t.Errorf("%s lacks the shared visibility predicate", name)
			}
		}
	}
}
