package service_test

import (
	"testing"

	"baton/server/internal/service"
)

func TestChatRunReplacesOnlyAnAutomaticTitle(t *testing.T) {
	const initialMessage = "帮我新建文案助手，让它为咖啡店写宣传语"
	const summary = "创建文案助手并编写宣传语"

	for _, tc := range []struct {
		name, title, want string
		rename, updated   bool
	}{
		{name: "new chat", want: summary, updated: true},
		{name: "named at creation", title: "My title", want: "My title"},
		{name: "manual rename to the same text", rename: true, want: initialMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := newRunFixture(t)
			chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
			chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Title: tc.title})
			if err != nil {
				t.Fatal(err)
			}
			_, err = chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: initialMessage})
			if err != nil {
				t.Fatal(err)
			}
			bundle := f.claimCollaborationRun(t)
			principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
			if err != nil {
				t.Fatal(err)
			}
			runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)

			// Unrelated settings changes preserve eligibility.
			autoMode := true
			if _, err := chats.Update(ctx, f.ws, f.owner, chat.ID, service.UpdateChatInput{AutoMode: &autoMode}); err != nil {
				t.Fatal(err)
			}
			if tc.rename {
				if _, err := chats.UpdateTitle(ctx, f.ws, f.owner, chat.ID, initialMessage); err != nil {
					t.Fatal(err)
				}
			}
			if updated, err := chats.SetAutomaticTitle(runCtx, f.ws, chat.ID, "  "+summary+"  "); err != nil || updated != tc.updated {
				t.Fatalf("set automatic title = %t, %v, want %t", updated, err, tc.updated)
			}
			if updated, err := chats.SetAutomaticTitle(runCtx, f.ws, chat.ID, "Another title"); err != nil || updated {
				t.Fatalf("set title again = %t, %v", updated, err)
			}
			detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
			if err != nil || detail.Chat.Title != tc.want {
				t.Fatalf("stored title = %q, %v, want %q", detail.Chat.Title, err, tc.want)
			}
		})
	}
}
