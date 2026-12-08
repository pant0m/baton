package service_test

import (
	"errors"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func TestQuickActionPromptValidationRejectsTemplatesAndEmbeddedMentions(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	qaSvc := service.NewQuickActionService(f.pool, f.q, comments, f.issues, statusClock)

	cases := []struct {
		name   string
		prompt string
	}{
		{
			name:   "mustache template variable",
			prompt: "Please summarize {{issue_title}} for the release notes.",
		},
		{
			name:   "embedded agent mention",
			prompt: "Check this and ping [@Bot](mention://agent/00000000-0000-0000-0000-000000000001).",
		},
		{
			name:   "embedded squad mention",
			prompt: "Escalate to [@Sec](mention://squad/00000000-0000-0000-0000-000000000002).",
		},
		{
			name:   "member mention",
			prompt: "Ping [@Pat](mention://member/00000000-0000-0000-0000-000000000003).",
		},
		{
			name:   "bare all mention",
			prompt: "Notify [@all](mention://all).",
		},
		{
			name:   "embedded all mention",
			prompt: "Notify [@all](mention://all/workspace).",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := qaSvc.Create(ctx, f.ws, f.owner, service.RoleOwner, service.CreateQuickActionInput{
				Name:   "Guard Test",
				Prompt: tc.prompt,
			})
			var valErr service.ErrValidation
			if !errors.As(err, &valErr) || valErr.Field != "prompt" {
				t.Fatalf("expected ErrValidation on field=prompt for %q, got %v", tc.prompt, err)
			}
			if strings.Contains(tc.prompt, "mention://") {
				for _, target := range []string{"member", "agent", "squad", "@all", "target_agent_id"} {
					if !strings.Contains(valErr.Message, target) {
						t.Errorf("validation must name %q: %s", target, valErr.Message)
					}
				}
			}
		})
	}

	// Code-quoted mustache syntax and ordinary prompts remain allowed.
	created, err := qaSvc.Create(ctx, f.ws, f.owner, service.RoleOwner, service.CreateQuickActionInput{
		Name:   "Template Code Review",
		Prompt: "Verify that Handlebars tokens like `{{user.name}}` are properly escaped.",
	})
	if err != nil {
		t.Fatalf("expected inline-code mustache example to be allowed, got %v", err)
	}

	references := "Check [issue](mention://issue/00000000-0000-0000-0000-000000000001) and [doc](mention://doc/00000000-0000-0000-0000-000000000002)."
	if _, err := qaSvc.Update(ctx, f.ws, created.ID, f.owner, service.RoleOwner, service.UpdateQuickActionInput{Prompt: &references}); err != nil {
		t.Fatalf("save issue and document references: %v", err)
	}

	// Update enforces the same prompt validation guardrail.
	badPrompt := "Run on {{issue_id}} now"
	_, err = qaSvc.Update(ctx, f.ws, created.ID, f.owner, service.RoleOwner, service.UpdateQuickActionInput{
		Prompt: &badPrompt,
	})
	var valErr service.ErrValidation
	if !errors.As(err, &valErr) || valErr.Field != "prompt" {
		t.Fatalf("expected ErrValidation on update field=prompt, got %v", err)
	}
}
