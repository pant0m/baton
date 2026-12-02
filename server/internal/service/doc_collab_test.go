package service_test

import (
	"baton/server/internal/service"
	"errors"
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
	in := service.LiveSave{Epoch: s.Epoch, Revision: 1, Content: "changed", State: []byte{1}, Contributors: []service.Actor{actor}, Writers: map[int]service.Actor{0: actor}}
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
