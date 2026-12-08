package service_test

import (
	"errors"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func TestIMBindingPreviewAndList(t *testing.T) {
	t.Parallel()
	h := newIMHarness(t, "slack", service.UpsertIMChannelInput{})
	ctx := t.Context()
	peer := addPhase3Member(t, h.f, "peer@example.test", "member")
	code := h.code("U1")
	preview, err := h.s.PreviewBinding(ctx, h.f.ws, h.f.owner, code)
	if err != nil || preview.Provider != "slack" || preview.AgentName != "Runner" || preview.SenderID != "U1" || preview.State != "ready" {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if err := h.s.BindSender(ctx, h.f.ws, h.f.owner, code); err != nil {
		t.Fatal(err)
	}
	if preview, err := h.s.PreviewBinding(ctx, h.f.ws, h.f.owner, code); err != nil || preview.State != "bound" {
		t.Fatalf("preview after binding: %+v %v", preview, err)
	}
	if err := h.s.BindSender(ctx, h.f.ws, h.f.owner, code); !errors.Is(err, service.ErrIMBindingNotFound) {
		t.Fatalf("replayed code: %v", err)
	}
	if _, err := h.s.PreviewBinding(ctx, h.f.ws, peer, code); !errors.Is(err, service.ErrIMBindingNotFound) {
		t.Fatalf("another member previewed a used code: %v", err)
	}
	if _, err := h.s.PreviewBinding(ctx, h.f.ws, h.f.owner, strings.Repeat("x", 43)); !errors.Is(err, service.ErrIMBindingNotFound) {
		t.Fatalf("unknown code: %v", err)
	}

	if _, err := h.f.pool.Exec(ctx, "UPDATE agents SET visibility='private' WHERE workspace_id=$1 AND id=$2", h.f.ws, h.f.agent); err != nil {
		t.Fatal(err)
	}
	hidden := h.code("U2")
	if preview, err := h.s.PreviewBinding(ctx, h.f.ws, peer, hidden); err != nil || preview.State != "forbidden" || preview.AgentName != "" {
		t.Fatalf("preview without agent access: %+v %v", preview, err)
	}
	if err := h.s.BindSender(ctx, h.f.ws, peer, hidden); !errors.Is(err, service.ErrIMBindingAgentForbidden) {
		t.Fatalf("binding without agent access: %v", err)
	}

	bindings, err := h.s.ListBindings(ctx, h.f.ws, h.f.owner)
	if err != nil || len(bindings) != 1 || !bindings[0].AgentAvailable || !bindings[0].CreatedAt.Equal(statusClock()) {
		t.Fatalf("bindings: %+v %v", bindings, err)
	}
	if _, err := h.f.pool.Exec(ctx, "UPDATE agents SET archived_at=$3 WHERE workspace_id=$1 AND id=$2", h.f.ws, h.f.agent, statusClock()); err != nil {
		t.Fatal(err)
	}
	if bindings, err := h.s.ListBindings(ctx, h.f.ws, h.f.owner); err != nil || len(bindings) != 1 || bindings[0].AgentAvailable {
		t.Fatalf("bindings to an archived agent: %+v %v", bindings, err)
	}
}
