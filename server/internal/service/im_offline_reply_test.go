package service_test

import (
	"strings"
	"testing"
	"time"

	"baton/server/internal/service"
)

func TestIMReplyWhenAgentDoesNotPickUpTheMessage(t *testing.T) {
	t.Parallel()
	h := newIMHarness(t, "slack", service.UpsertIMChannelInput{})
	h.s.RunPollInterval = 10 * time.Millisecond
	h.s.ReplyTimeout = 150 * time.Millisecond
	h.bind("U1", h.f.owner)
	h.mu.Lock()
	before := len(h.replies)
	h.mu.Unlock()

	res := h.slack("U1", "hello agent", false)
	if res.RunID == nil {
		t.Fatalf("message did not queue a run: %+v", res)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.mu.Lock()
		got := append([]string(nil), h.replies[before:]...)
		h.mu.Unlock()
		if len(got) > 0 || time.Now().After(deadline) {
			if len(got) != 1 || !strings.Contains(got[0], "智能体") || !strings.Contains(got[0], "已保存") {
				t.Fatalf("replies after the wait: %q", got)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var status string
	if err := h.f.pool.QueryRow(t.Context(), "SELECT status FROM runs WHERE workspace_id=$1 AND id=$2", h.f.ws, *res.RunID).Scan(&status); err != nil || status != "queued" {
		t.Fatalf("run status %q: %v", status, err)
	}
	time.Sleep(200 * time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.replies) != before+1 {
		t.Fatalf("offline notice repeated: %q", h.replies[before:])
	}
}
