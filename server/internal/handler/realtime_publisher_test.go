package handler

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/realtime"
	"baton/server/internal/service"
)

func TestRealtimePublisherDropsAndLogsEncodingFailures(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	p := realtimePublisher{hub: realtime.NewHub(), logger: slog.New(slog.NewTextHandler(&logs, nil))}
	p.Publish(service.Event{Type: service.EventIssueCreated, Value: "unexpected type"})
	issue := service.Issue{}
	issue.Position = math.Inf(1)
	p.Publish(service.Event{Type: service.EventIssueUpdated, Value: issue})
	output := logs.String()
	// A mismatched value is a checked error, never a recovered panic.
	if strings.Count(output, "encode realtime event") != 2 || strings.Contains(output, "panic=") || strings.Count(output, "error=") != 2 {
		t.Fatalf("encoding error log = %s", output)
	}
}

func TestRuntimeAndAgentRealtimePayloadsContainOnlyID(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	for _, kind := range []string{service.EventRuntimeChanged, service.EventAgentChanged, service.EventLabelChanged, service.EventWorkspaceChanged} {
		payload, err := realtimePayload(service.Event{Type: kind, Value: id})
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(payload)
		if err != nil || string(body) != `{"id":"`+id.String()+`"}` {
			t.Fatalf("%s payload = %s, %v", kind, body, err)
		}
	}
}

func TestIssueRealtimePayloadAlwaysHasLabelArray(t *testing.T) {
	t.Parallel()
	payload, err := realtimePayload(service.Event{Type: service.EventIssueUpdated, Value: service.Issue{}})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(payload)
	if err != nil || !strings.Contains(string(body), `"labels":[]`) {
		t.Fatalf("issue payload = %s, %v, want an empty labels array", body, err)
	}
}
