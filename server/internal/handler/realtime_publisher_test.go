package handler

import (
	"bytes"
	"log/slog"
	"math"
	"strings"
	"testing"

	"baton/server/internal/realtime"
	"baton/server/internal/service"
)

func TestRealtimePublisherDropsAndLogsEncodingFailures(t *testing.T) {
	var logs bytes.Buffer
	p := realtimePublisher{hub: realtime.NewHub(), logger: slog.New(slog.NewTextHandler(&logs, nil))}
	p.Publish(service.Event{Type: service.EventIssueCreated, Value: "unexpected type"})
	issue := service.Issue{}
	issue.Position = math.Inf(1)
	p.Publish(service.Event{Type: service.EventIssueUpdated, Value: issue})
	output := logs.String()
	if strings.Count(output, "encode realtime event") != 2 || !strings.Contains(output, "panic=") || !strings.Contains(output, "error=") {
		t.Fatalf("encoding error log = %s", output)
	}
}
