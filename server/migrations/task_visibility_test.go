package migrations_test

import (
	"baton/server/internal/testutil"
	"os"
	"strings"
	"testing"
)

// Keep task disclosure checks inside the SQL statement, before ordering and limiting.
func TestTaskDisclosureUsesMemberVisibleIssues(t *testing.T) {
	for file, names := range map[string][]string{
		"inbox.sql":            {"CreateInboxItem", "ListInboxItems", "ListArchivedInboxItems", "ListSnoozedInboxItems", "GetInboxCount", "GetInboxItemEnriched"},
		"issue_reviews.sql":    {"ListMyPendingReviews"},
		"member_departure.sql": {"SettleDepartingIssueOwnersAndReviewers"},
	} {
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

func TestDeliveryNoticeLookupIndex(t *testing.T) {
	pool := testutil.NewDB(t)
	var found bool
	err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname=current_schema() AND tablename='inbox_items' AND indexdef LIKE '%(workspace_id, user_id, issue_id, kind)%')`).Scan(&found)
	if err != nil || !found {
		t.Fatalf("recipient/task/kind index exists=%t, err=%v", found, err)
	}
}
