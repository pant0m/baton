package service_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func skillRevisionSources(t *testing.T, s *service.SkillService, ws, id uuid.UUID) (service.SkillRevisionList, []string) {
	t.Helper()
	list, err := s.ListRevisions(t.Context(), ws, id)
	if err != nil {
		t.Fatal(err)
	}
	sources := make([]string, 0, len(list.Revisions))
	for i, item := range list.Revisions {
		if want := int32(len(list.Revisions) - i); item.Revision != want {
			t.Fatalf("revision order = %+v, want newest first without gaps", list.Revisions)
		}
		sources = append(sources, item.SourceKind)
	}
	return list, sources
}

func TestSkillRevisionsRecordEditsFilesAndRollback(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewSkillService(f.pool, q, statusClock)
	admin := createWorkspaceUser(t, q, "skill-history-admin@example.com")
	ctx := service.WithMemberActor(t.Context(), admin)

	created, err := s.ImportBundle(ctx, f.ws, admin, service.SkillImportBundle{
		Name: "review", Description: "Review changes", Content: "# Review\nStep one",
		Files: []service.SkillFileInput{{RelPath: "docs/b.md", Content: "b"}, {RelPath: "docs/a.md", Content: "a"}},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	original := *created.Skill
	id := original.ID
	list, sources := skillRevisionSources(t, s, f.ws, id)
	if !slices.Equal(sources, []string{service.RevisionSourceCreate}) || list.CurrentSHA256 != list.Revisions[0].ContentSHA256 {
		t.Fatalf("history after create = %+v", list)
	}
	first := list.Revisions[0]
	if first.CreatedByType != service.ActorMember || first.CreatedByID != admin || first.FileCount != 2 || first.Name != "review" {
		t.Fatalf("create revision = %+v", first)
	}
	bundle := protocol.SkillBundle{Name: original.Name, Description: original.Description, Content: original.Content}
	for _, file := range original.Files {
		bundle.Files = append(bundle.Files, protocol.SkillFileBundle{RelPath: file.RelPath, Content: file.Content})
	}
	if first.ContentSHA256 != protocol.SkillBundleHash(bundle) {
		t.Fatalf("revision hash %s differs from the run claim hash %s", first.ContentSHA256, protocol.SkillBundleHash(bundle))
	}

	if _, err := s.Update(ctx, f.ws, id, service.SkillPatch{AutoBind: new(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, f.ws, id, service.SkillPatch{Description: new("Review changes")}); err != nil {
		t.Fatal(err)
	}
	if _, sources := skillRevisionSources(t, s, f.ws, id); len(sources) != 1 {
		t.Fatalf("edits that keep the content recorded revisions: %v", sources)
	}
	if _, err := s.Update(ctx, f.ws, id, service.SkillPatch{Description: new("Review every change"), Content: new("# Review\nStep two")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFile(ctx, f.ws, id, service.UpsertSkillFileInput{SkillFileInput: service.SkillFileInput{RelPath: "docs/c.md", Content: "c"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFile(ctx, f.ws, id, "docs/a.md"); err != nil {
		t.Fatal(err)
	}
	list, sources = skillRevisionSources(t, s, f.ws, id)
	want := []string{service.RevisionSourceUpdate, service.RevisionSourceUpdate, service.RevisionSourceUpdate, service.RevisionSourceCreate}
	if !slices.Equal(sources, want) || list.Revisions[0].FileCount != 2 || list.CurrentSHA256 != list.Revisions[0].ContentSHA256 {
		t.Fatalf("history after edits = %v, %+v", sources, list)
	}

	snapshot, err := s.Revision(t.Context(), f.ws, id, 1)
	if err != nil || snapshot.Content != original.Content || snapshot.Description != "Review changes" ||
		len(snapshot.Files) != 2 || snapshot.Files[0] != (service.SkillFileInput{RelPath: "docs/a.md", Content: "a"}) ||
		snapshot.Files[1] != (service.SkillFileInput{RelPath: "docs/b.md", Content: "b"}) {
		t.Fatalf("revision 1 = %+v, %v", snapshot, err)
	}
	if _, err := s.Revision(t.Context(), f.ws, id, 99); !errors.Is(err, service.ErrSkillRevisionNotFound) {
		t.Fatalf("missing revision = %v", err)
	}
	if _, err := s.Revision(t.Context(), f.ws, uuid.New(), 1); !errors.Is(err, service.ErrSkillNotFound) {
		t.Fatalf("revision of a missing skill = %v", err)
	}

	restored, err := s.Rollback(ctx, f.ws, id, 1)
	if err != nil || restored.Content != original.Content || restored.Description != original.Description || !restored.AutoBind ||
		len(restored.Files) != 2 || restored.Files[0].RelPath != "docs/a.md" || restored.Files[1].Content != "b" {
		t.Fatalf("rollback = %+v, %v", restored, err)
	}
	list, sources = skillRevisionSources(t, s, f.ws, id)
	if len(sources) != 5 || sources[0] != service.RevisionSourceRollback || list.Revisions[0].ContentSHA256 != first.ContentSHA256 ||
		list.CurrentSHA256 != first.ContentSHA256 || list.Revisions[0].CreatedByID != admin {
		t.Fatalf("history after rollback = %v, %+v", sources, list)
	}
	if _, err := s.Rollback(ctx, f.ws, id, 1); err != nil {
		t.Fatal(err)
	}
	if _, sources := skillRevisionSources(t, s, f.ws, id); len(sources) != 5 {
		t.Fatalf("rolling back to the current content recorded a revision: %v", sources)
	}
	if _, err := s.Rollback(ctx, f.ws, id, 42); !errors.Is(err, service.ErrSkillRevisionNotFound) {
		t.Fatalf("rollback to a missing revision = %v", err)
	}

	chief := uuid.New()
	runCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		WorkspaceID: f.ws, AgentID: chief, IsChiefOfStaff: true, TriggerUserID: admin, TriggerUserRole: service.RoleOwner,
	}, "baton_run_skill_history")
	if _, err := s.Rollback(runCtx, f.ws, id, 2); err != nil {
		t.Fatal(err)
	}
	list, _ = skillRevisionSources(t, s, f.ws, id)
	if latest := list.Revisions[0]; latest.CreatedByType != service.ActorAgent || latest.CreatedByID != chief {
		t.Fatalf("a Chief of Staff rollback is credited to %s %s", latest.CreatedByType, latest.CreatedByID)
	}

	other, err := service.NewWorkspaceService(f.pool, q, statusClock).Create(t.Context(), f.owner, service.CreateWorkspaceInput{Name: "Other", Slug: "other-skills"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListRevisions(t.Context(), other.ID, id); !errors.Is(err, service.ErrSkillNotFound) {
		t.Fatalf("history from another workspace = %v", err)
	}
	if _, err := s.Rollback(ctx, other.ID, id, 1); !errors.Is(err, service.ErrSkillNotFound) {
		t.Fatalf("rollback from another workspace = %v", err)
	}

	if err := s.DeleteSkill(ctx, f.ws, id); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM skill_revisions WHERE workspace_id = $1 AND skill_id = $2", f.ws, id).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("deleted skill kept %d revisions: %v", remaining, err)
	}
}

func TestSkillRevisionBaselineForSkillsWithoutHistory(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewSkillService(f.pool, q, statusClock)
	editor := createWorkspaceUser(t, q, "skill-baseline-editor@example.com")
	ctx := service.WithMemberActor(t.Context(), editor)
	var id uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO skills (workspace_id, name, description, content, source_kind, created_by, created_at, updated_at)
		VALUES ($1, 'legacy', 'Legacy skill', $2, 'manual', $3, $4, $4) RETURNING id`,
		f.ws, "---\nname: legacy\ndescription: Legacy skill\n---\nOld body", f.owner, statusNow.Add(-48*time.Hour)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `INSERT INTO skill_files (workspace_id, skill_id, rel_path, content, size_bytes, created_at, updated_at)
		VALUES ($1, $2, 'notes.md', 'legacy notes', 12, now(), now())`, f.ws, id); err != nil {
		t.Fatal(err)
	}

	toggled, err := s.Update(ctx, f.ws, id, service.SkillPatch{AutoBind: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := skillRevisionSources(t, s, f.ws, id); len(list.Revisions) != 0 {
		t.Fatalf("an edit that kept the content started history: %+v", list)
	}
	if _, err := s.Update(ctx, f.ws, id, service.SkillPatch{Content: new("New body")}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFile(ctx, f.ws, id, "notes.md"); err != nil {
		t.Fatal(err)
	}
	list, sources := skillRevisionSources(t, s, f.ws, id)
	if !slices.Equal(sources, []string{service.RevisionSourceUpdate, service.RevisionSourceUpdate, service.RevisionSourceBaseline}) {
		t.Fatalf("history = %v", sources)
	}
	baseline := list.Revisions[2]
	if baseline.CreatedByType != service.ActorMember || baseline.CreatedByID != f.owner || !baseline.CreatedAt.Equal(toggled.UpdatedAt) ||
		baseline.FileCount != 1 || list.Revisions[1].CreatedByID != editor {
		t.Fatalf("baseline = %+v, edit = %+v", baseline, list.Revisions[1])
	}

	restored, err := s.Rollback(ctx, f.ws, id, 1)
	if err != nil || !strings.HasSuffix(restored.Content, "Old body") || len(restored.Files) != 1 ||
		restored.Files[0].RelPath != "notes.md" || restored.Files[0].Content != "legacy notes" {
		t.Fatalf("rollback to the baseline = %+v, %v", restored, err)
	}
}

func TestSkillRevisionImportsAndNameConflicts(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewSkillService(f.pool, q, statusClock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	upload := service.SkillImportBundle{Name: "deploy", Description: "Ship releases", Content: "v1", SourceKind: "upload",
		Files: []service.SkillFileInput{{RelPath: "run.sh", Content: "echo v1"}}}
	imported, err := s.ImportBundle(ctx, f.ws, f.owner, upload, "")
	if err != nil {
		t.Fatal(err)
	}
	id := imported.Skill.ID
	if _, err := s.ImportBundle(ctx, f.ws, f.owner, upload, "overwrite"); err != nil {
		t.Fatal(err)
	}
	upload.Content, upload.Files = "v2", []service.SkillFileInput{{RelPath: "run.sh", Content: "echo v2"}}
	if _, err := s.ImportBundle(ctx, f.ws, f.owner, upload, "overwrite"); err != nil {
		t.Fatal(err)
	}
	if _, sources := skillRevisionSources(t, s, f.ws, id); !slices.Equal(sources, []string{service.RevisionSourceImport, service.RevisionSourceImport}) {
		t.Fatalf("history after imports = %v", sources)
	}

	if _, err := s.Update(ctx, f.ws, id, service.SkillPatch{Name: new("deploy-next")}); err != nil {
		t.Fatal(err)
	}
	taken, err := s.ImportBundle(ctx, f.ws, f.owner, service.SkillImportBundle{Name: "deploy", Description: "Another skill", Content: "other"}, "")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := s.Rollback(ctx, f.ws, id, 1)
	if err != nil || restored.Name != "deploy-next" || !strings.Contains(restored.Content, "name: \"deploy-next\"") ||
		!strings.HasSuffix(restored.Content, "v1") || restored.Files[0].Content != "echo v1" {
		t.Fatalf("rollback while the old name is taken = %+v, %v", restored, err)
	}
	if err := s.DeleteSkill(ctx, f.ws, taken.Skill.ID); err != nil {
		t.Fatal(err)
	}
	restored, err = s.Rollback(ctx, f.ws, id, 2)
	if err != nil || restored.Name != "deploy" || !strings.HasSuffix(restored.Content, "v2") {
		t.Fatalf("rollback once the name is free = %+v, %v", restored, err)
	}
	_, sources := skillRevisionSources(t, s, f.ws, id)
	if !slices.Equal(sources[:2], []string{service.RevisionSourceRollback, service.RevisionSourceRollback}) || len(sources) != 5 {
		t.Fatalf("history after rollbacks = %v", sources)
	}
}
