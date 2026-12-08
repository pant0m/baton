package service_test

import (
	"baton/server/internal/service"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestPluginDataAccessAndQuota(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	s := service.NewPluginService(f.pool, f.q, statusClock)
	owner := service.WithViewer(t.Context(), f.owner, service.RoleOwner)
	p, err := s.InstallTemplate(owner, f.ws, f.owner, "issue-insights", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "todo")
	bundle := f.mustClaim(t, f.seedRun(t, issue.ID))
	principal, err := f.runs.AuthenticateRunToken(t.Context(), bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	run := service.WithRunPrincipal(t.Context(), principal, bundle.RunToken)
	put := service.PluginDataInput{Value: json.RawMessage(`{"value":7}`)}
	if err := s.PutData(run, f.ws, p.ID, "report", put); !errors.Is(err, service.ErrPluginNotBound) {
		t.Fatalf("unbound write: %v", err)
	}
	if _, err := s.DeleteData(run, f.ws, p.ID, "report", nil); !errors.Is(err, service.ErrPluginNotBound) {
		t.Fatalf("unbound delete: %v", err)
	}
	if _, err := s.BindPlugin(owner, f.ws, f.agent, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.PutData(run, f.ws, p.ID, "report", put); err != nil {
		t.Fatal(err)
	}
	member := service.WithViewer(t.Context(), addPhase3Member(t, f, "reader@example.com", "member"), service.RoleMember)
	if _, err := s.GetData(member, f.ws, p.ID, "report", nil); err != nil {
		t.Fatal(err)
	}
	if value, err := s.GetData(member, f.ws, p.ID, "never-written", nil); err != nil || value != nil {
		t.Fatalf("unwritten key: %s %v", value, err)
	}
	if _, err := s.GetData(member, f.ws, uuid.New(), "report", nil); !errors.Is(err, service.ErrPluginNotFound) {
		t.Fatalf("missing plugin: %v", err)
	}
	ordered := service.PluginDataInput{Value: json.RawMessage(`[{"zeta": 1, "alpha": 2, "mid": 3}]`)}
	if err := s.PutData(run, f.ws, p.ID, "ordered", ordered); err != nil {
		t.Fatal(err)
	}
	if value, err := s.GetData(member, f.ws, p.ID, "ordered", nil); err != nil || string(value) != `[{"zeta":1,"alpha":2,"mid":3}]` {
		t.Fatalf("key order: %s %v", value, err)
	}
	if _, err := s.DeleteData(member, f.ws, p.ID, "ordered", nil); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("member delete: %v", err)
	}
	if removed, err := s.DeleteData(run, f.ws, p.ID, "ordered", nil); err != nil || removed != 1 {
		t.Fatalf("delete written key: removed=%d err=%v, want 1", removed, err)
	}
	if removed, err := s.DeleteData(run, f.ws, p.ID, "ordered", nil); err != nil || removed != 0 {
		t.Fatalf("delete key that is gone: removed=%d err=%v, want 0", removed, err)
	}
	if value, err := s.GetData(member, f.ws, p.ID, "ordered", nil); err != nil || value != nil {
		t.Fatalf("deleted key: %s %v", value, err)
	}
	private, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(owner, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	put.ProjectID = &private.ID
	if err := s.PutData(owner, f.ws, p.ID, "report", put); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetData(member, f.ws, p.ID, "report", &private.ID); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("private scope: %v", err)
	}
	if err := s.PutData(member, f.ws, p.ID, "report", put); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("member write: %v", err)
	}
	if _, err := s.GetData(service.WithViewer(t.Context(), uuid.New(), service.RoleGuest), f.ws, p.ID, "report", nil); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("guest read: %v", err)
	}
	put.ProjectID = nil
	for _, v := range []string{`true`, `[1]`, `{"x":"\u0000"}`, `{"x":"` + strings.Repeat("x", 65536) + `"}`} {
		put.Value = json.RawMessage(v)
		if err := s.PutData(owner, f.ws, p.ID, "report", put); err == nil {
			t.Fatal("invalid value accepted")
		}
	}
	put.Value = json.RawMessage(`{"value":2}`)
	for i := 2; i < 128; i++ {
		if err := s.PutData(owner, f.ws, p.ID, fmt.Sprintf("key-%d", i), put); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutData(owner, f.ws, p.ID, "one-more", put); err == nil {
		t.Fatal("key quota exceeded")
	}
	if _, err := s.DeleteData(owner, f.ws, p.ID, "key-127", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.PutData(owner, f.ws, p.ID, "one-more", put); err != nil {
		t.Fatalf("write after freeing a key: %v", err)
	}
	if err := s.PutData(owner, f.ws, p.ID, "report", put); err != nil {
		t.Fatalf("replacement at quota: %v", err)
	}
	put.Value = json.RawMessage(`{"x":"` + strings.Repeat("x", 65519) + `"}`)
	for i := 2; i < 18; i++ {
		err = s.PutData(owner, f.ws, p.ID, fmt.Sprintf("key-%d", i), put)
		if i < 17 && err != nil {
			t.Fatal(err)
		}
	}
	if err == nil {
		t.Fatal("total byte quota exceeded")
	}
	if err := s.Delete(owner, f.ws, p.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM plugin_data WHERE workspace_id=$1 AND plugin_id=$2", f.ws, p.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("uninstall: %d %v", left, err)
	}
}
