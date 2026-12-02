package service_test

import (
	"baton/server/internal/service"
	"errors"
	"github.com/google/uuid"
	"testing"
)

func TestCollabSaveAtomicAndStale(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	d, err := docs.Create(ctx, f.ws, actor, service.CreateDocInput{Title: "Live", Content: "original"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := docs.CollabSnapshot(ctx, f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	in := service.LiveSave{Epoch: s.Epoch, Revision: 1, Content: "changed", State: []byte{1}, Contributors: []service.Actor{actor}, Writers: []service.WriterRange{{Start: 0, End: 7, Actor: actor}}}
	saved, err := docs.SaveLive(ctx, f.ws, d.ID, actor, in)
	if err != nil || saved.Revision != 2 {
		t.Fatalf("save: %v %v", saved, err)
	}
	if _, err = docs.SaveLive(ctx, f.ws, d.ID, actor, in); !errors.As(err, new(*service.DocRevisionConflictError)) {
		t.Fatalf("stale save: %v", err)
	}
	s, err = docs.CollabSnapshot(ctx, f.ws, d.ID)
	if err != nil || s.StateRevision != 2 || string(s.State) != string(in.State) {
		t.Fatalf("snapshot: %v %v", s, err)
	}
}

func TestLiveHistoryKeepsMovedBlockAuthorAndGroupsSingleWriter(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	owner := service.Actor{Type: service.ActorMember, ID: f.owner}
	writer := service.Actor{Type: service.ActorMember, ID: uuid.New()}
	d, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Attribution", Content: "keep\n\nmove"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := docs.CollabSnapshot(ctx, f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	in := service.LiveSave{Epoch: s.Epoch, Revision: 1, Content: "move\n\nnew", State: []byte{1}, Contributors: []service.Actor{writer}, Writers: []service.WriterRange{{Start: 0, End: 9, Actor: writer}}}
	if _, err := docs.SaveLive(ctx, f.ws, d.ID, owner, in); !errors.As(err, new(service.ErrValidation)) {
		t.Fatalf("save admitted under a reader instead of its writer: %v", err)
	}
	d, err = docs.SaveLive(service.WithMemberActor(ctx, writer.ID), f.ws, d.ID, writer, in)
	if err != nil || d.BlockAuthors[0].Actor != owner || d.BlockAuthors[1].Actor != writer {
		t.Fatalf("moved and changed block authors: %v, %v", d.BlockAuthors, err)
	}
	in.Revision = 2
	in.Content = "move\n\nnewer"
	_, err = docs.SaveLive(service.WithMemberActor(ctx, writer.ID), f.ws, d.ID, writer, in)
	if err != nil {
		t.Fatal(err)
	}
	r, err := docs.Revision(ctx, f.ws, d.ID, 3)
	if err != nil || r.GroupRevision != 2 {
		t.Fatalf("group = %d, %v", r.GroupRevision, err)
	}
}

func TestCollabHeadTracksEpochAndUTF8Bytes(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	d, e := docs.Create(ctx, f.ws, service.Actor{Type: service.ActorMember, ID: f.owner}, service.CreateDocInput{Title: "Live head", Content: "測"})
	if e != nil {
		t.Fatal(e)
	}
	head, e := docs.CollabHead(ctx, f.ws, d.ID)
	if e != nil || head.ContentBytes != 3 || head.Revision != 1 || head.Epoch != uuid.Nil {
		t.Fatalf("initial head %v %v", head, e)
	}
	s, e := docs.CollabSnapshot(ctx, f.ws, d.ID)
	if e != nil {
		t.Fatal(e)
	}
	head, e = docs.CollabHead(ctx, f.ws, d.ID)
	if e != nil || head.Epoch != s.Epoch {
		t.Fatalf("initialized epoch %v %v", head, e)
	}
}

func TestTitleUpdateAcrossLiveBodySave(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	d, err := docs.Create(ctx, f.ws, actor, service.CreateDocInput{Title: "Before", Content: "original"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = docs.Update(ctx, f.ws, d.ID, actor, service.UpdateDocInput{ExpectedRevision: 1, Content: new("typed")})
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := docs.Update(ctx, f.ws, d.ID, actor, service.UpdateDocInput{ExpectedRevision: 1, Title: new("After")})
	if err != nil || renamed.Title != "After" || renamed.Content != "typed" {
		t.Fatalf("title-only update: %v %v", renamed, err)
	}
	_, err = docs.Update(ctx, f.ws, d.ID, actor, service.UpdateDocInput{ExpectedRevision: 1, Title: new("Concurrent")})
	if !errors.As(err, new(*service.DocRevisionConflictError)) {
		t.Fatalf("concurrent rename: %v", err)
	}
}
