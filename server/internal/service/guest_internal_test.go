package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestGuestTextChecksOnlyNewAgentMentions(t *testing.T) {
	t.Parallel()
	guest, member := uuid.New(), uuid.New()
	agent := "[@Builder](mention://agent/" + uuid.NewString() + ")"
	squad := "[@Crew](mention://squad/" + uuid.NewString() + ")"
	asGuest := WithViewer(context.Background(), guest, RoleGuest)
	guestActor := Actor{Type: ActorMember, ID: guest}
	for _, body := range []string{agent, squad, "[@all](mention://all/all)", "see " + agent} {
		if err := checkGuestText(asGuest, guestActor, &body); err != ErrGuestMentionForbidden {
			t.Errorf("guest text %q = %v, want ErrGuestMentionForbidden", body, err)
		}
	}
	people := "[@Ann](mention://member/" + uuid.NewString() + ") and `[@x](mention://agent/" + uuid.NewString() + ")`"
	if err := checkGuestText(asGuest, guestActor, &people); err != nil {
		t.Errorf("member mention and code = %v", err)
	}
	edited := agent + " plus a fix"
	if err := checkGuestTextEdit(asGuest, guestActor, agent, &edited); err != nil {
		t.Errorf("keeping a member's agent mention = %v", err)
	}
	asMember := WithViewer(context.Background(), member, RoleMember)
	if err := checkGuestText(asMember, Actor{Type: ActorMember, ID: member}, &edited); err != nil {
		t.Errorf("member text = %v", err)
	}
	if err := checkGuestHandoff(asGuest, guestActor, &Actor{Type: ActorSquad, ID: uuid.New()}); err != ErrGuestAgentForbidden {
		t.Errorf("guest squad handoff = %v", err)
	}
	if err := checkGuestHandoff(asGuest, guestActor, &Actor{Type: ActorMember, ID: member}); err != nil {
		t.Errorf("guest member handoff = %v", err)
	}
	if shouldEvaluateAutopilotEvent(asGuest, guestActor) || !shouldEvaluateAutopilotEvent(asMember, Actor{Type: ActorMember, ID: member}) {
		t.Error("autopilot events must skip guests and keep members")
	}
}

func TestGuestProjectListValidation(t *testing.T) {
	t.Parallel()
	a, b := uuid.New(), uuid.New()
	ids, err := guestProjectIDs(RoleGuest, []uuid.UUID{b, a, b})
	if err != nil || len(ids) != 2 {
		t.Fatalf("distinct guest projects = %v, %v", ids, err)
	}
	if _, err := guestProjectIDs(RoleGuest, nil); err == nil {
		t.Error("a guest invite without projects was accepted")
	}
	if _, err := guestProjectIDs(RoleMember, []uuid.UUID{a}); err == nil {
		t.Error("a member invite with projects was accepted")
	}
	if ids, err := guestProjectIDs(RoleAdmin, nil); err != nil || len(ids) != 0 {
		t.Errorf("admin invite projects = %v, %v", ids, err)
	}
	if _, err := distinctGuestProjects([]uuid.UUID{uuid.Nil}, false); err == nil {
		t.Error("a nil project ID was accepted")
	}
}
