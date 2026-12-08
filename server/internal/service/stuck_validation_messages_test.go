package service_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestStuckValidationMessagesGiveNextStep(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Validation target")})
	if err != nil {
		t.Fatal(err)
	}
	commentRes, err := f.comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: "Hello"})
	if err != nil {
		t.Fatal(err)
	}

	attachments := service.NewAttachmentService(f.pool, f.q, nil, statusClock, nil)
	issuesWithAttachments := service.NewIssueService(f.pool, f.q, statusClock, f.statuses, &service.IssueDeleteHooks{
		Attachments: attachments.OnIssueDeleted,
	})
	commentsWithoutStorage := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	plugins := service.NewPluginService(f.pool, f.q, statusClock)
	props := service.NewIssuePropertyService(f.pool, f.q, statusClock)
	peerAsks := service.NewPeerAskService(f.pool, f.q, f.runs, statusClock)
	autopilots := service.NewAutopilotService(f.pool, f.q, f.issues, statusClock, nil)

	missingAttachment := uuid.New()
	pluginID := uuid.New()

	cases := []struct {
		name      string
		call      func() error
		wantField string
		mustHave  []string
	}{
		{
			name: "depends_on on update points to dependency CLI and MCP tool",
			call: func() error {
				_, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
					DependsOn: []string{f.parent.Identifier},
				})
				return err
			},
			wantField: "depends_on",
			mustHave:  []string{"baton issue dependency add", "baton_add_issue_dependency"},
		},
		{
			name: "defer_start on update names status_key",
			call: func() error {
				_, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
					DeferStart: true,
				})
				return err
			},
			wantField: "defer_start",
			mustHave:  []string{"status_key", "--status"},
		},
		{
			name: "defer_start on batch names status_key",
			call: func() error {
				_, err := f.issues.Batch(ctx, f.ws, f.actor, service.RoleOwner, service.BatchIssuesInput{
					IssueIDs:   []uuid.UUID{issue.ID},
					Action:     "update",
					DeferStart: true,
				})
				return err
			},
			wantField: "defer_start",
			mustHave:  []string{"status_key", "--status"},
		},
		{
			name: "position on create says to omit field",
			call: func() error {
				pos := 1.0
				_, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
					Title:    new("With position"),
					Position: &pos,
				})
				return err
			},
			wantField: "position",
			mustHave:  []string{"omit", "position"},
		},
		{
			name: "revision on create says to omit field",
			call: func() error {
				rev := int32(1)
				_, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
					Title:    new("With revision"),
					Revision: &rev,
				})
				return err
			},
			wantField: "revision",
			mustHave:  []string{"omit", "revision"},
		},
		{
			name: "invalid label IDs on batch names offending ID",
			call: func() error {
				_, err := f.issues.Batch(ctx, f.ws, f.actor, service.RoleOwner, service.BatchIssuesInput{
					IssueIDs:       []uuid.UUID{issue.ID},
					Action:         "update",
					RemoveLabelIDs: []uuid.UUID{uuid.Nil},
				})
				return err
			},
			wantField: "remove_label_ids",
			mustHave:  []string{uuid.Nil.String(), "baton label list"},
		},
		{
			name: "invalid attachment IDs names offending attachment ID",
			call: func() error {
				rev := int32(1)
				_, err := issuesWithAttachments.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
					Revision:                 &rev,
					DescriptionAttachmentIDs: []uuid.UUID{missingAttachment},
				})
				return err
			},
			wantField: "description_attachment_ids",
			mustHave:  []string{missingAttachment.String(), "baton attachment upload"},
		},
		{
			name: "attachments unavailable says why and next step",
			call: func() error {
				_, err := commentsWithoutStorage.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
					Body:          "With attachment",
					AttachmentIDs: []uuid.UUID{missingAttachment},
				})
				return err
			},
			wantField: "attachment_ids",
			mustHave:  []string{"storage", "omit"},
		},
		{
			name: "comment edit revision required says where to read it",
			call: func() error {
				_, err := f.comments.Edit(ctx, f.ws, commentRes.Comment.ID, f.actor, service.RoleOwner, service.EditCommentInput{
					Body: "Edited",
				})
				return err
			},
			wantField: "revision",
			mustHave:  []string{"baton comment list", "revision"},
		},
		{
			name: "issue description attachments revision required says where to read it",
			call: func() error {
				_, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
					DescriptionAttachmentIDs: []uuid.UUID{},
				})
				return err
			},
			wantField: "revision",
			mustHave:  []string{"baton issue get", "revision"},
		},
		{
			name: "plugin data expected JSON value gives object/row-array shape",
			call: func() error {
				return plugins.PutData(ctx, f.ws, pluginID, "metrics", service.PluginDataInput{})
			},
			wantField: "value",
			mustHave:  []string{"JSON object", "array of row objects", "{"},
		},
		{
			name: "plugin data non-object row gives row-object shape",
			call: func() error {
				return plugins.PutData(ctx, f.ws, pluginID, "metrics", service.PluginDataInput{
					Value: json.RawMessage(`[123]`),
				})
			},
			wantField: "value[0]",
			mustHave:  []string{"row object", "{"},
		},
		{
			name: "issue property kind is required lists allowed kinds",
			call: func() error {
				_, err := props.Create(ctx, f.ws, f.actor, service.IssuePropertyInput{
					Name: new("Severity"),
				})
				return err
			},
			wantField: "kind",
			mustHave:  []string{"text", "number", "select", "multi_select", "actor", "multi_actor"},
		},
		{
			name: "peer ask target agent unbound points to roster",
			call: func() error {
				_, err := peerAsks.Ask(f.leaderCtx, f.ws, f.parent.Identifier, service.CreatePeerAskInput{
					TargetAgentID: f.backend.ID,
					Body:          "Help?",
				})
				return err
			},
			wantField: "target_agent_id",
			mustHave:  []string{f.backend.Name, "baton agent list", "roster"},
		},
		{
			name: "autopilot invalid IANA timezone gives example",
			call: func() error {
				_, err := autopilots.Create(ctx, f.ws, f.owner, service.CreateAutopilotInput{
					Name:               "Daily triage",
					TriggerKind:        "schedule",
					CronExpression:     "0 9 * * *",
					Timezone:           "Mars/Olympus",
					AssigneeType:       "agent",
					AssigneeID:         &f.agent,
					IssueTitleTemplate: "Daily check",
				})
				return err
			},
			wantField: "timezone",
			mustHave:  []string{"Mars/Olympus", "Asia/Shanghai", "UTC"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			var validation service.ErrValidation
			if !errors.As(err, &validation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if validation.Field != tc.wantField {
				t.Errorf("field = %q, want %q (msg = %q)", validation.Field, tc.wantField, validation.Message)
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(validation.Message, want) {
					t.Errorf("message = %q, missing %q", validation.Message, want)
				}
			}
		})
	}
}
