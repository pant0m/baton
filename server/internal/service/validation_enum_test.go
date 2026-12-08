package service_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestInvalidWorkspaceEnumCap(t *testing.T) {
	t.Parallel()
	many := []string{"s1", "s2", "s3", "s4", "s5"}
	capped := service.InvalidWorkspaceEnumError("status_key", "bad", many, 3, "baton status list")
	if capped.Field != "status_key" || !strings.Contains(capped.Message, `"bad"`) ||
		!strings.Contains(capped.Message, "s1, s2, s3") || strings.Contains(capped.Message, "s4") ||
		!strings.Contains(capped.Message, "2 more") || !strings.Contains(capped.Message, "baton status list") {
		t.Fatalf("capped = %+v", capped)
	}
}

func TestEnumValidationSites(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	labels := service.NewLabelService(f.pool, f.q, statusClock)
	lbl, err := labels.Create(ctx, f.ws, f.actor, service.CreateLabelInput{Name: "backend", Color: "#ef4444"})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Enum target")})
	if err != nil {
		t.Fatal(err)
	}
	missingLabel := uuid.New()

	cases := []struct {
		name      string
		call      func() error
		wantField string
		mustHave  []string
	}{
		{
			name: "issue priority",
			call: func() error {
				_, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
					Title:    new("Bad priority"),
					Priority: new("critical"),
				})
				return err
			},
			wantField: "priority",
			mustHave:  []string{"critical", "none", "low", "medium", "high", "urgent"},
		},
		{
			name: "issue type key",
			call: func() error {
				_, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
					Title:        new("Bad type"),
					IssueTypeKey: new("epic"),
				})
				return err
			},
			wantField: "issue_type_key",
			mustHave:  []string{"epic", "task", "bug", "research", "baton issue-type list"},
		},
		{
			name: "issue sort",
			call: func() error {
				_, _, err := f.issues.List(ctx, f.ws, service.IssueListInput{Sort: "alphabetical"})
				return err
			},
			wantField: "sort",
			mustHave:  []string{"alphabetical", "position", "updated", "created", "number", "priority"},
		},
		{
			name: "project status",
			call: func() error {
				_, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
					Name:   new("Proj"),
					Status: new("stalled"),
				})
				return err
			},
			wantField: "status",
			mustHave:  []string{"stalled", "planned", "in_progress", "paused", "completed", "cancelled"},
		},
		{
			name: "project priority",
			call: func() error {
				_, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
					Name:     new("Proj"),
					Priority: new("p0"),
				})
				return err
			},
			wantField: "priority",
			mustHave:  []string{"p0", "none", "low", "medium", "high", "urgent"},
		},
		{
			name: "run status",
			call: func() error {
				_, _, err := f.runs.List(ctx, f.ws, service.RunListInput{Status: "pending"})
				return err
			},
			wantField: "status",
			mustHave:  []string{"pending", "queued", "claimed", "running", "completed", "failed", "cancelled"},
		},
		{
			name: "filter_rules unknown field",
			call: func() error {
				return service.ValidateIssueFilterRules("filter_rules", &service.IssueFilterRules{
					Op:         "and",
					Conditions: []service.IssueFilterRule{{Field: "bogus_field", Op: "is", Value: "x"}},
				})
			},
			wantField: "filter_rules",
			mustHave:  []string{"bogus_field", "status_key", "priority", "assignee", "self_completed"},
		},
		{
			name: "filter_rules invalid self_completed enum",
			call: func() error {
				return service.ValidateIssueFilterRules("filter_rules", &service.IssueFilterRules{
					Op:         "and",
					Conditions: []service.IssueFilterRule{{Field: "self_completed", Op: "is", Value: "maybe"}},
				})
			},
			wantField: "filter_rules",
			mustHave:  []string{"maybe", "true", "false"},
		},
		{
			name: "filter_rules invalid due enum",
			call: func() error {
				return service.ValidateIssueFilterRules("filter_rules", &service.IssueFilterRules{
					Op:         "and",
					Conditions: []service.IssueFilterRule{{Field: "due", Op: "is", Value: "tomorrow"}},
				})
			},
			wantField: "filter_rules",
			mustHave:  []string{"tomorrow", "overdue", "today", "week", "none"},
		},
		{
			name: "wakeup condition type",
			call: func() error {
				_, err := wakeups.CreateForIssue(ctx, f.ws, issue.Identifier, f.actor, service.CreateIssueWakeupInput{
					AgentID:   &f.agent,
					Prompt:    "Check",
					Condition: &service.WakeupConditionInput{Type: "webhook"},
				})
				return err
			},
			wantField: "condition.type",
			mustHave:  []string{"webhook", "issue_status", "run_finished", "periodic"},
		},
		{
			name: "thinking level",
			call: func() error {
				_, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{
					Name:          new("Thinker"),
					ThinkingLevel: new("ultra"),
				})
				return err
			},
			wantField: "thinking_level",
			mustHave:  []string{"ultra", "off", "minimal", "low", "medium", "high", "xhigh", "max"},
		},
		{
			name: "workspace status key lists active keys and command",
			call: func() error {
				_, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
					Title:     new("Unknown status"),
					StatusKey: new("nonexistent_status"),
				})
				return err
			},
			wantField: "status_key",
			mustHave:  []string{"nonexistent_status", "todo", "in_progress", "done", "baton status list"},
		},
		{
			name: "workspace label ID lists valid labels and command",
			call: func() error {
				_, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
					SetLabels: true,
					LabelIDs:  []uuid.UUID{missingLabel},
				})
				return err
			},
			wantField: "label_ids",
			mustHave:  []string{missingLabel.String(), lbl.ID.String(), "baton label list"},
		},
	}

	_ = time.Second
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
