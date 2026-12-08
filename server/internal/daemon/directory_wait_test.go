package daemon

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestDirectoryWaitReportsHolderAndClearsOnAcquisition(t *testing.T) {
	t.Parallel()
	var locks DirLocks
	dir := t.TempDir()
	holder, waiter := uuid.New(), uuid.New()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	unlock, err := locks.Acquire(withDirectoryWait(ctx, holder, nil), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	reports := make(chan protocol.DirectoryWaitRequest, 4)
	d := newRunTestDaemon(t, "", waiter, func(action string, w http.ResponseWriter, r *http.Request) {
		if action != "directory-wait" || r.Method != http.MethodPut || r.URL.Path != runRoute(waiter, "directory-wait") {
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
		}
		reports <- readRequest[protocol.DirectoryWaitRequest](t, r)
		w.WriteHeader(http.StatusNoContent)
	})
	done := make(chan error, 1)
	go func() {
		release, err := locks.Acquire(d.directoryWaitContext(ctx, waiter), dir)
		if err == nil {
			release()
		}
		done <- err
	}()
	want := func(waiting bool, id uuid.UUID) {
		t.Helper()
		select {
		case got := <-reports:
			expected := protocol.DirectoryWaitRequest{
				RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, Waiting: waiting, BlockerRunID: id,
			}
			if got != expected {
				t.Fatalf("directory wait report = %+v, want %+v", got, expected)
			}
		case <-ctx.Done():
			t.Fatal("missing directory wait report")
		}
	}
	want(true, holder)
	unlock()
	want(false, uuid.Nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
