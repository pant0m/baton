package service_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"baton/server/internal/service"
)

func TestEnableChiefOfStaff(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	if _, err := f.pool.Exec(ctx, `DELETE FROM agents WHERE workspace_id=$1 AND is_chief_of_staff`, f.ws); err != nil {
		t.Fatal(err)
	}
	f.createBoundAgent(t, service.ChiefOfStaffDefaultName)
	run := service.WithRunPrincipal(ctx, service.RunPrincipal{IsChiefOfStaff: true, TriggerUserRole: service.RoleOwner}, "test")
	if _, err := f.agents.EnableChiefOfStaff(run, f.ws, f.owner); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("enable using chief run = %v", err)
	}
	var events atomic.Int32
	f.agents.SetPublisher(testEventPublisher(func(ev service.Event) {
		if ev.WorkspaceID == f.ws && ev.Type == service.EventAgentChanged {
			events.Add(1)
		}
	}))
	var wg sync.WaitGroup
	var chiefs [4]service.AgentResponse
	for i := range chiefs {
		wg.Go(func() {
			row, err := f.agents.EnableChiefOfStaff(ctx, f.ws, f.owner)
			if err != nil {
				t.Errorf("concurrent enable: %v", err)
			}
			chiefs[i] = row
		})
	}
	wg.Wait()
	chief := chiefs[0]
	if !chief.IsChiefOfStaff || chief.Name != "接力官（默认）" || chief.RuntimeID == nil || *chief.RuntimeID != f.runtime.ID || events.Load() != 1 {
		t.Fatalf("created chief = %+v, events = %d", chief, events.Load())
	}
	for _, row := range chiefs[1:] {
		if row.ID != chief.ID || !row.UpdatedAt.Equal(chief.UpdatedAt) {
			t.Fatalf("concurrent enable returned a different chief: %+v", row)
		}
	}
	if _, err := f.agents.Archive(ctx, f.ws, chief.ID); err != nil {
		t.Fatal(err)
	}
	f.createBoundAgent(t, chief.Name)
	before := events.Load()
	restored, err := f.agents.EnableChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil || restored.ID != chief.ID || restored.ArchivedAt != nil || restored.Name != "接力官（默认2）" ||
		restored.RuntimeID == nil || *restored.RuntimeID != f.runtime.ID || events.Load() != before+1 {
		t.Fatalf("restored chief = %+v, %v, events = %d", restored, err, events.Load())
	}
}
