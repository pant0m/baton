package handler

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

// realtimePayloadCase describes one service event: a value the service really
// attaches, and whether it is chat-scoped (owner-only).
type realtimePayloadCase struct {
	value any
	// anyValue marks refetch-only events whose payload ignores Value.
	anyValue bool
	private  bool
}

// realtimePayloadCases must name every Event* constant of
// internal/service/events.go; TestRealtimePayloadCoversEveryServiceEvent
// fails otherwise, so a new event cannot ship without a payload encoder.
func realtimePayloadCases() map[string]realtimePayloadCase {
	id := uuid.New()
	return map[string]realtimePayloadCase{
		service.EventIssueCreated:            {value: service.Issue{}},
		service.EventIssueUpdated:            {value: service.Issue{}},
		service.EventIssueDeleted:            {value: id},
		service.EventCommentCreated:          {value: service.Comment{}},
		service.EventCommentUpdated:          {value: service.Comment{}},
		service.EventCommentDeleted:          {value: service.CommentDeletion{ID: id, IssueID: id}},
		service.EventActivityCreated:         {value: id},
		service.EventIssueAttachmentsChanged: {value: id},
		service.EventProjectCreated:          {value: service.Project{}},
		service.EventProjectUpdated:          {value: service.Project{}},
		service.EventProjectDeleted:          {value: id},
		service.EventProjectResourceChanged:  {value: id},
		service.EventStatusChanged:           {anyValue: true},
		service.EventWorkflowChanged:         {anyValue: true},
		service.EventRuntimeChanged:          {value: id},
		service.EventAgentChanged:            {value: id},
		service.EventSquadChanged:            {value: id},
		service.EventSkillChanged:            {value: id},
		service.EventMCPChanged:              {value: id},
		service.EventRunChanged:              {value: service.RunChanged{ID: id, Scope: "issue", IssueID: &id}},
		service.EventRunInputChanged:         {value: service.RunInputChanged{Scope: "issue", IssueID: &id}},
		service.EventChatChanged:             {value: db.Chat{ID: id}, private: true},
		service.EventChatDeleted:             {value: id, private: true},
		service.EventChatMessageChanged:      {value: db.ChatMessage{ID: id, ChatID: id}, private: true},
		service.EventChatViewChanged:         {anyValue: true, private: true},
		service.EventChatPinnedAgentsChanged: {anyValue: true, private: true},
		service.EventRunEventCreated:         {value: service.RunEventCreated{RunID: id, Seq: 1}},
		service.EventPinChanged:              {anyValue: true},
		service.EventIssuePositionsChanged:   {value: "todo"},
		service.EventLabelChanged:            {value: id},
		service.EventIssueTypeChanged:        {value: id},
		service.EventWorkspaceChanged:        {value: id},
		service.EventMemberChanged:           {value: id},
		service.EventInviteChanged:           {value: id},
		service.EventPersonalInvitesChanged:  {anyValue: true, private: true},
		service.EventIssueViewChanged:        {value: id},
		service.EventInboxChanged:            {anyValue: true},
		service.EventIssuePRChanged:          {value: id},
		service.EventRuntimeProfileChanged:   {value: id},
		service.EventIssueEnvironmentChanged: {value: id},
		service.EventDocAccessChanged:        {anyValue: true},
		service.EventDocChanged:              {value: id, private: true},
		service.EventDocDeleted:              {value: id, private: true},
		service.EventDocCommentChanged:       {value: service.DocCommentChanged{ID: id, DocID: id}, private: true},
		service.EventDocFolderChanged:        {value: id},
		service.EventIssueDeliverableChanged: {value: service.IssueDeliverableChanged{ID: id, IssueID: id}},
		service.EventPeerAskChanged:          {value: service.PeerAskChanged{ID: id, IssueID: id}},
		service.EventCommentReactionChanged:  {value: service.CommentReactionChanged{IssueID: id, CommentID: id}},
		service.EventWakeupChanged:           {value: service.WakeupChanged{ID: id, IssueID: &id}},
		service.EventIssueSubscriberChanged:  {value: service.IssueSubscriberChanged{IssueID: id, UserID: id}},
		service.EventIssueReadChanged:        {value: id},
		service.EventMessagingChannelChanged: {value: service.MessagingChannelChanged{ID: id, AgentID: id}},
		service.EventAutopilotChanged:        {value: id},
		service.EventQuickActionChanged:      {value: id},
		service.EventProjectFolderChanged:    {value: id},
		service.EventIssuePropertyChanged:    {anyValue: true},
	}
}

// serviceEventTypes parses internal/service/events.go and returns the value
// of every Event* string constant, keyed by constant name.
func serviceEventTypes(t *testing.T) map[string]string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "service", "events.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range value.Names {
				if !strings.HasPrefix(name.Name, "Event") || i >= len(value.Values) {
					continue
				}
				lit, ok := value.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s must be a string literal so this test can read it", name.Name)
				}
				text, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out[name.Name] = text
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("found no Event* constants in internal/service/events.go; update this test")
	}
	return out
}

func TestRealtimePayloadCoversEveryServiceEvent(t *testing.T) {
	t.Parallel()
	cases := realtimePayloadCases()
	defined := map[string]bool{}
	for name, eventType := range serviceEventTypes(t) {
		defined[eventType] = true
		if _, ok := cases[eventType]; !ok {
			t.Errorf("service.%s (%q) has no realtimePayloadCases entry; add one and teach realtimePayload to encode it", name, eventType)
		}
	}
	for eventType := range cases {
		if !defined[eventType] {
			t.Errorf("realtimePayloadCases names %q, which internal/service/events.go no longer defines", eventType)
		}
	}
}

func TestRealtimePayloadEncodesEveryEvent(t *testing.T) {
	t.Parallel()
	owner := uuid.New()
	for eventType, c := range realtimePayloadCases() {
		t.Run(eventType, func(t *testing.T) {
			event := service.Event{Type: eventType, Value: c.value}
			if c.private {
				event.UserID = &owner
			}
			payload, err := realtimePayload(event)
			if err != nil {
				t.Fatalf("realtimePayload: %v", err)
			}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			if !json.Valid(body) || !strings.HasPrefix(string(body), "{") {
				t.Fatalf("payload %s is not a JSON object", body)
			}
		})
	}
}

func TestRealtimePayloadRejectsMismatchedValues(t *testing.T) {
	t.Parallel()
	owner := uuid.New()
	type unexpected struct{ Bogus int }
	for eventType, c := range realtimePayloadCases() {
		if c.anyValue {
			continue
		}
		t.Run(eventType, func(t *testing.T) {
			for _, value := range []any{nil, unexpected{}, &unexpected{}} {
				event := service.Event{Type: eventType, Value: value, UserID: &owner}
				var payload any
				var err error
				func() {
					defer func() {
						if recovered := recover(); recovered != nil {
							t.Fatalf("realtimePayload panicked on %T: %v", value, recovered)
						}
					}()
					payload, err = realtimePayload(event)
				}()
				if err == nil || payload != nil {
					t.Fatalf("realtimePayload(%T) = %v, %v; want an error", value, payload, err)
				}
				if !strings.Contains(err.Error(), eventType) {
					t.Fatalf("error %q does not name the event type", err)
				}
			}
		})
	}
}

func TestRealtimePayloadRequiresAudienceForPrivateEvents(t *testing.T) {
	t.Parallel()
	owner := uuid.New()
	chatID := uuid.New()
	cases := realtimePayloadCases()
	// Run events become chat-scoped when they belong to a chat run.
	for eventType, value := range map[string]any{
		service.EventRunChanged:      service.RunChanged{Scope: "chat", ChatID: &chatID},
		service.EventRunEventCreated: service.RunEventCreated{ChatID: &chatID},
		service.EventRunInputChanged: service.RunInputChanged{Scope: "chat", ChatID: &chatID},
		service.EventWakeupChanged:   service.WakeupChanged{ID: uuid.New(), ChatID: &chatID},
	} {
		cases[eventType] = realtimePayloadCase{value: value, private: true}
	}
	privateTypes := []string{}
	for eventType, c := range cases {
		event := service.Event{Type: eventType, Value: c.value}
		payload, err := realtimePayload(event)
		if c.private {
			privateTypes = append(privateTypes, eventType)
			if err == nil || payload != nil {
				t.Errorf("%s: encoded a private event without an audience: %v", eventType, payload)
			}
			event.UserID = &owner
			if _, err := realtimePayload(event); err != nil {
				t.Errorf("%s: with an audience: %v", eventType, err)
			}
		} else if err != nil {
			t.Errorf("%s: workspace event without an audience: %v", eventType, err)
		}
	}
	slices.Sort(privateTypes)
	want := []string{
		service.EventChatChanged, service.EventChatDeleted, service.EventChatMessageChanged, service.EventChatViewChanged, service.EventChatPinnedAgentsChanged,
		service.EventDocChanged, service.EventDocDeleted, service.EventDocCommentChanged,
		service.EventPersonalInvitesChanged,
		service.EventRunChanged, service.EventRunEventCreated, service.EventRunInputChanged,
		service.EventWakeupChanged,
	}
	slices.Sort(want)
	if !slices.Equal(privateTypes, want) {
		t.Fatalf("private events = %v, want %v", privateTypes, want)
	}
}

func TestRealtimePayloadRejectsUnknownEvent(t *testing.T) {
	t.Parallel()
	if payload, err := realtimePayload(service.Event{Type: "nope:changed", Value: uuid.New()}); err == nil || payload != nil {
		t.Fatalf("unknown event encoded: %v, %v", payload, err)
	}
}

func TestDocumentEventsRequireReader(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	for _, e := range []service.Event{{Type: service.EventDocChanged, Value: id}, {Type: service.EventDocCommentChanged, Value: service.DocCommentChanged{DocID: id, ID: id}}} {
		if _, err := realtimePayload(e); err == nil {
			t.Errorf("%s encodes without a reader", e.Type)
		}
	}
}
