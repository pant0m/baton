package service_test

import (
	"errors"
	"testing"

	"baton/server/internal/service"
	"github.com/google/uuid"
)

func TestChatIssueReceiptIsAtomicOwnerScopedAndSurvivesResponseLoss(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	ctx := t.Context()
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Private context"})
	if err != nil {
		t.Fatal(err)
	}
	source := &service.ChatIssueSource{ChatID: chat.ID, MessageID: sent.Message.ID}
	other := service.Actor{Type: "member", ID: uuid.New()}
	in := service.IssueInput{Title: new("Publish only this"), ChatSource: source}
	if _, err := f.issues.Create(ctx, f.ws, other, in); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("other member created issue: %v", err)
	}
	type result struct {
		issue service.Issue
		err   error
	}
	results := make(chan result, 2)
	for _, title := range []string{"Edited in drawer", "Edited on chat page"} {
		go func() {
			input := in
			input.Title = &title
			row, err := f.issues.Create(ctx, f.ws, f.actor, input)
			results <- result{row, err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.issue.ID == uuid.Nil || first.issue.ID != second.issue.ID ||
		first.issue.Title != second.issue.Title || first.issue.Description != "" {
		t.Fatalf("concurrent drafts: %+v, %+v", first, second)
	}
	id, err := chats.IssueReceipt(ctx, f.ws, f.owner, chat.ID, sent.Message.ID)
	if err != nil || id.IssueID == nil || *id.IssueID != first.issue.ID || id.DeletedIssueID != nil {
		t.Fatalf("recover reply: %v, %v", id, err)
	}
	if _, err := chats.IssueReceipt(ctx, f.ws, other.ID, chat.ID, sent.Message.ID); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("private receipt: %v", err)
	}
	if err := chats.Delete(ctx, f.ws, f.owner, chat.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Get(ctx, f.ws, first.issue.Identifier); err != nil {
		t.Fatalf("published task disappeared: %v", err)
	}
}

func TestChatIssueDeletedRequiresAnExplicitReplacementOfTheCurrentReceipt(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	ctx := t.Context()
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Private draft"})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(expected *uuid.UUID) (service.Issue, error) {
		return f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Public excerpt"),
			ChatSource: &service.ChatIssueSource{ChatID: chat.ID, MessageID: sent.Message.ID, ReplaceDeletedIssueID: expected}})
	}
	first, err := publish(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.issues.Delete(ctx, f.ws, first.Identifier, f.actor, "owner"); err != nil {
		t.Fatal(err)
	}
	lookup, err := chats.IssueReceipt(ctx, f.ws, f.owner, chat.ID, sent.Message.ID)
	if err != nil || lookup.IssueID != nil || lookup.DeletedIssueID == nil || *lookup.DeletedIssueID != first.ID {
		t.Fatalf("deleted receipt: %+v, %v", lookup, err)
	}
	for _, stale := range []*uuid.UUID{nil, new(uuid.New())} {
		if _, err := publish(stale); !errors.Is(err, service.ErrChatIssueDeleted) {
			t.Fatalf("resurrected deleted issue: %v", err)
		}
	}
	type result struct {
		issue service.Issue
		err   error
	}
	replies := make(chan result, 2)
	for range 2 {
		go func() { row, err := publish(&first.ID); replies <- result{row, err} }()
	}
	left, right := <-replies, <-replies
	if left.err != nil || right.err != nil || left.issue.ID == first.ID || left.issue.ID != right.issue.ID {
		t.Fatalf("concurrent replacement: %+v / %+v", left, right)
	}
	if err := f.issues.Delete(ctx, f.ws, left.issue.Identifier, f.actor, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := publish(&first.ID); !errors.Is(err, service.ErrChatIssueDeleted) {
		t.Fatalf("old replacement request resurrected its successor: %v", err)
	}
	if _, err := publish(&left.issue.ID); err != nil {
		t.Fatalf("cannot replace the latest deleted issue: %v", err)
	}
}
