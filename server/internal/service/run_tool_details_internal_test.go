package service

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func samePayload(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var a, b any
	if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(want), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("payload = %s, want %s", got, want)
	}
}

func TestWithoutToolDetails(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, kind, payload, want string }{
		{"start keeps the call and drops its input", protocol.EventKindToolStart,
			`{"callId":"c1","name":"shell","args":{"command":"cat .env"},"partial":true}`,
			`{"callId":"c1","name":"shell","redacted":true}`},
		{"update drops the partial output", protocol.EventKindToolUpdate,
			`{"callId":"c1","name":"shell","result":"partial output","partial":true}`,
			`{"callId":"c1","name":"shell","redacted":true}`},
		{"end keeps status and duration", protocol.EventKindToolEnd,
			`{"callId":"c1","name":"shell","result":{"stdout":"x"},"isError":true,"truncated":true,"durationMs":12}`,
			`{"callId":"c1","name":"shell","isError":true,"durationMs":12,"redacted":true}`},
		{"an unreadable tool event keeps nothing", protocol.EventKindToolEnd, `{"name":"shell","result":"x"}`, `{"redacted":true}`},
		{"untranslated turn blocks keep only a type", protocol.EventKindMessage,
			`{"type":"turn_end","texts":["Done"],"thinkings":["Plan"],"error":"stopped","unsupported":[{"type":"toolCall","arguments":{"command":"cat .env"}},{"type":"a type with spaces","data":"x"},"raw"]}`,
			`{"type":"turn_end","texts":["Done"],"thinkings":["Plan"],"error":"stopped","unsupported":[{"type":"toolCall","redacted":true},{"redacted":true},{"redacted":true}]}`},
		{"a turn without such blocks is unchanged", protocol.EventKindMessage,
			`{"type":"turn_end","texts":["Done"],"thinkings":[]}`, `{"type":"turn_end","texts":["Done"],"thinkings":[]}`},
		{"streamed text is unchanged", protocol.EventKindMessage, `{"type":"delta","delta":"cat .env"}`, `{"type":"delta","delta":"cat .env"}`},
		{"thinking is unchanged", protocol.EventKindThinking, `{"type":"block","text":"cat .env"}`, `{"type":"block","text":"cat .env"}`},
		{"errors are unchanged", protocol.EventKindError, `{"message":"tool failed"}`, `{"message":"tool failed"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			samePayload(t, withoutToolDetails(tc.kind, json.RawMessage(tc.payload)), tc.want)
		})
	}
}

func TestCanReadToolDetails(t *testing.T) {
	t.Parallel()
	creator, other, runID := uuid.New(), uuid.New(), uuid.New()
	restricted := db.Agent{ToolDetailsVisibility: ToolDetailsRestricted, CreatedBy: creator}
	open := db.Agent{ToolDetailsVisibility: ToolDetailsEveryone, CreatedBy: creator}
	reader := func(user uuid.UUID, role string) context.Context {
		return WithViewer(context.Background(), user, role)
	}
	runToken := func(run uuid.UUID) context.Context {
		return WithRunPrincipal(reader(other, RoleOwner), RunPrincipal{RunID: run, TriggerUserID: other, TriggerUserRole: RoleOwner}, "bat_run_test")
	}
	for _, tc := range []struct {
		name  string
		ctx   context.Context
		agent db.Agent
		want  bool
	}{
		{"anyone reads an unrestricted agent", reader(other, RoleMember), open, true},
		{"no reader still reads an unrestricted agent", context.Background(), open, true},
		{"a member does not read a restricted agent", reader(other, RoleMember), restricted, false},
		{"the creator reads it while a member", reader(creator, RoleMember), restricted, true},
		{"an admin reads it", reader(other, RoleAdmin), restricted, true},
		{"the owner reads it", reader(other, RoleOwner), restricted, true},
		{"no reader does not read it", context.Background(), restricted, false},
		{"a run token reads its own run", runToken(runID), restricted, true},
		{"a run token started by the owner does not read another run", runToken(uuid.New()), restricted, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := canReadToolDetails(tc.ctx, tc.agent, runID); got != tc.want {
				t.Fatalf("canReadToolDetails = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRunEventViewMasksAfterHidingDetails(t *testing.T) {
	t.Parallel()
	view := runEventView{hideToolDetails: true, maskSecrets: true, secrets: []string{"shell-secret-name"}}
	items := view.items([]protocol.RunEventItem{
		{Seq: 1, Kind: protocol.EventKindToolStart, Payload: json.RawMessage(`{"callId":"c1","name":"shell-secret-name","args":{"command":"cat .env"}}`)},
		{Seq: 2, Kind: protocol.EventKindMessage, Payload: json.RawMessage(`{"type":"delta","delta":"uses shell-secret-name"}`)},
	})
	samePayload(t, items[0].Payload, `{"callId":"c1","name":"[REDACTED_SECRET]","redacted":true}`)
	samePayload(t, items[1].Payload, `{"type":"delta","delta":"uses [REDACTED_SECRET]"}`)

	plain := []protocol.RunEventItem{{Seq: 1, Kind: protocol.EventKindToolStart, Payload: json.RawMessage(`{"callId":"c1","args":{}}`)}}
	if got := (runEventView{}).items(plain); &got[0] != &plain[0] {
		t.Fatal("an unrestricted owner view copied the events")
	}
}
