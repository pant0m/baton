package daemon

import (
	"context"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func (d *daemon) directoryWaitContext(ctx context.Context, runID uuid.UUID) context.Context {
	return withDirectoryWait(ctx, runID, func(waiting bool, blocker uuid.UUID) {
		reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		// Availability reporting is advisory. Start and finish also clear the report.
		_ = d.client.ReportDirectoryWait(reqCtx, runID, protocol.DirectoryWaitRequest{
			RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, Waiting: waiting, BlockerRunID: blocker,
		})
	})
}
