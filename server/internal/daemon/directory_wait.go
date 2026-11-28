package daemon

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func (d *daemon) directoryWaitContext(ctx context.Context, runID uuid.UUID) context.Context {
	return withDirectoryWait(ctx, runID, func(waiting bool, blocker uuid.UUID) {
		reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		// Availability reporting is advisory. Start and finish also clear the report.
		_, _ = d.client.do(reqCtx, http.MethodPut, runRoute(runID, "directory-wait"),
			protocol.DirectoryWaitRequest{
				RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, Waiting: waiting, BlockerRunID: blocker,
			}, nil, http.StatusNoContent)
	})
}
