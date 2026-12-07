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
	writer := service.Actor{Type: service.ActorMember, ID: addPhase3Member(t, f, "second-writer@example.test", service.RoleMember)}
	d, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Attribution", Content: "keep\n\nmove"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := docs.CollabSnapshot(ctx, f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	in := service.LiveSave{Epoch: s.Epoch, Revision: 1, Content: "move\n\nnew", State: []byte{1}, Contributors: []service.Actor{writer}, Writers: []service.WriterRange{{Start: 0, End: 9, Actor: writer}}}
	d, err = docs.SaveLive(ctx, f.ws, d.ID, owner, in)
	if err != nil || len(d.BlockAuthors) != 1 || d.BlockAuthors[0].Actor != writer || d.BlockAuthors[0].End != 9 {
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

func TestTitleUpdateHonoursExpectedRevision(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	d, err := docs.Create(ctx, f.ws, actor, service.CreateDocInput{Title: "Before", Content: "first\n\nmiddle\n\nlast"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = docs.Update(ctx, f.ws, d.ID, actor, service.UpdateDocInput{ExpectedRevision: 1, Content: new("first changed\n\nmiddle\n\nlast")})
	if err != nil {
		t.Fatal(err)
	}
	var conflict *service.DocRevisionConflictError
	if _, err = docs.Update(ctx, f.ws, d.ID, actor, service.UpdateDocInput{ExpectedRevision: 1, Title: new("Stale title")}); !errors.As(err, &conflict) || conflict.CurrentDoc.Revision != 2 || conflict.CurrentDoc.Title != "Before" {
		t.Fatalf("stale title-only update = %v (conflict=%+v), want DocRevisionConflictError at rev 2", err, conflict)
	}
	if _, err = docs.Update(ctx, f.ws, d.ID, actor, service.UpdateDocInput{
		ExpectedRevision: 1, Title: new("Stale title with mergeable body"), Content: new("first\n\nmiddle\n\nlast changed"),
	}); !errors.As(err, &conflict) || conflict.CurrentDoc.Revision != 2 || conflict.CurrentDoc.Title != "Before" {
		t.Fatalf("stale title+content update = %v (conflict=%+v), want DocRevisionConflictError at rev 2", err, conflict)
	}
	renamed, err := docs.Update(ctx, f.ws, d.ID, actor, service.UpdateDocInput{ExpectedRevision: 2, Title: new("After")})
	if err != nil || renamed.Title != "After" || renamed.Revision != 3 || renamed.Content != "first changed\n\nmiddle\n\nlast" {
		t.Fatalf("title update at current revision = %+v, %v", renamed, err)
	}
}

func TestLiveWriterRangesUseUTF8Coordinates(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Bytes"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := docs.CollabSnapshot(ctx, f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	in := service.LiveSave{Epoch: s.Epoch, Revision: 1, Content: "a😀b", State: []byte{1}, Contributors: []service.Actor{f.actor}}
	for _, bounds := range [][][2]int{{{-1, 1}}, {{0, 7}}, {{1, 2}}, {{2, 5}}, {{2, 2}}, {{1, 5}, {0, 1}}, {{0, 5}, {1, 6}}} {
		in.Writers = nil
		for _, span := range bounds {
			in.Writers = append(in.Writers, service.WriterRange{Start: span[0], End: span[1], Actor: f.actor})
		}
		if _, err = docs.SaveLive(ctx, f.ws, d.ID, f.actor, in); !errors.As(err, new(service.ErrValidation)) {
			t.Fatalf("%v: %v", bounds, err)
		}
	}
	in.Writers = []service.WriterRange{{Start: 1, End: 5, Actor: f.actor}}
	d, err = docs.SaveLive(ctx, f.ws, d.ID, f.actor, in)
	if err != nil || len(d.BlockAuthors) != 3 || d.BlockAuthors[1].Start != 1 || d.BlockAuthors[1].End != 5 {
		t.Fatal(d.BlockAuthors, err)
	}
}

func TestCollabSnapshotNeutralizesLegacyDocMentions(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Host"})
	if err != nil {
		t.Fatal(err)
	}
	target := uuid.New()
	if _, err := f.pool.Exec(ctx, "UPDATE docs SET content = $1 WHERE workspace_id = $2 AND id = $3", "See [Secret Title](mention://doc/"+target.String()+")", f.ws, d.ID); err != nil {
		t.Fatal(err)
	}
	s, err := docs.CollabSnapshot(ctx, f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := "See [doc](mention://doc/" + target.String() + ")"
	if s.Content != want {
		t.Fatalf("got %q, want %q", s.Content, want)
	}
}

func TestLiveDuplicateParagraphRetainsNeighborAuthor(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	writer := service.Actor{Type: service.ActorMember, ID: addPhase3Member(t, f, "writer@example.test", service.RoleMember)}
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Paragraph attribution", Content: "one\n\ntwo\n\nthree"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := docs.CollabSnapshot(ctx, f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	d, err = docs.SaveLive(service.WithMemberActor(ctx, writer.ID), f.ws, d.ID, writer, service.LiveSave{
		Epoch: snapshot.Epoch, Revision: d.Revision, State: []byte{1}, Content: "two\n\ntwo\n\nthree",
		Contributors: []service.Actor{writer}, Writers: []service.WriterRange{{Start: 0, End: 5, Actor: writer}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.BlockAuthors) != 3 || d.BlockAuthors[0].Actor != writer || d.BlockAuthors[1].Actor != f.actor || d.BlockAuthors[2].Actor != f.actor {
		t.Fatalf("paragraph authors = %+v", d.BlockAuthors)
	}
}
