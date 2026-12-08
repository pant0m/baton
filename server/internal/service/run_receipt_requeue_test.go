package service_test

import (
	"testing"

	db "baton/server/pkg/db/generated"
)

func TestRequeueUndeliveredRunClearsContextReceipt(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	id := f.seedRun(t, issue.ID)
	bundle, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim)
	if err != nil || bundle == nil || bundle.Run.ID != id {
		t.Fatalf("claim = %v, %v", bundle != nil, err)
	}
	var stored bool
	if err := f.pool.QueryRow(t.Context(), "SELECT context_receipt IS NOT NULL FROM runs WHERE workspace_id = $1 AND id = $2", f.ws, id).Scan(&stored); err != nil || !stored {
		t.Fatalf("claim did not record a context receipt: %v", err)
	}
	row, err := f.q.RequeueUndeliveredRun(t.Context(), db.RequeueUndeliveredRunParams{WorkspaceID: f.ws, ID: id, UpdatedAt: statusClock()})
	if err != nil || row.Status != "queued" || row.ContextReceipt != nil {
		t.Fatalf("requeue = %s receipt %q, %v", row.Status, row.ContextReceipt, err)
	}
}
