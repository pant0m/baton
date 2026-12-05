package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

var ErrSkillRevisionNotFound = errors.New("skill revision not found")

// Revision sources. A baseline is the state of a record that existed before
// history was kept, saved just before its first recorded change.
const (
	RevisionSourceBaseline = "baseline"
	RevisionSourceCreate   = "create"
	RevisionSourceUpdate   = "update"
	RevisionSourceImport   = "import"
	RevisionSourceRefresh  = "refresh"
	RevisionSourceRollback = "rollback"
)

type SkillRevisionSummary struct {
	ID            uuid.UUID `json:"id"`
	Revision      int32     `json:"revision"`
	SourceKind    string    `json:"source_kind"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	FileCount     int32     `json:"file_count"`
	ContentSHA256 string    `json:"content_sha256"`
	CreatedByType string    `json:"created_by_type"`
	CreatedByID   uuid.UUID `json:"created_by_id"`
	CreatedAt     time.Time `json:"created_at"`
}

type SkillRevision struct {
	SkillRevisionSummary
	Content string           `json:"content"`
	Files   []SkillFileInput `json:"files"`
}

type SkillRevisionList struct {
	// CurrentSHA256 fingerprints the skill as it is now, so clients can tell
	// which revisions match it.
	CurrentSHA256 string                 `json:"current_sha256"`
	Revisions     []SkillRevisionSummary `json:"revisions"`
}

// revisionWrite describes the change a new revision records.
type revisionWrite struct {
	source string
	author Actor
	at     time.Time
}

// revisionAuthor credits a revision to the authenticated actor. Internal
// writes without one are credited to fallback, the member who owns the record.
func revisionAuthor(ctx context.Context, fallback uuid.UUID) Actor {
	if actor, err := ActorFromContext(ctx); err == nil {
		return actor
	}
	return Actor{Type: ActorMember, ID: fallback}
}

// skillSnapshot is the versioned state of a skill. Files are sorted by path.
type skillSnapshot struct {
	name, description, content string
	files                      []SkillFileInput
	// at is when this state was written; it dates a baseline revision.
	at time.Time
}

func newSkillSnapshot(row db.Skill, files []SkillFileInput) skillSnapshot {
	sorted := make([]SkillFileInput, len(files))
	copy(sorted, files)
	slices.SortFunc(sorted, func(a, b SkillFileInput) int { return strings.Compare(a.RelPath, b.RelPath) })
	return skillSnapshot{name: row.Name, description: row.Description, content: row.Content, files: sorted, at: row.UpdatedAt}
}

func readSkillSnapshot(ctx context.Context, q *db.Queries, row db.Skill) (skillSnapshot, error) {
	rows, err := q.ListSkillFiles(ctx, db.ListSkillFilesParams{WorkspaceID: row.WorkspaceID, SkillID: row.ID})
	if err != nil {
		return skillSnapshot{}, fmt.Errorf("list skill files: %w", err)
	}
	files := make([]SkillFileInput, 0, len(rows))
	for _, file := range rows {
		files = append(files, SkillFileInput{RelPath: file.RelPath, Content: file.Content})
	}
	return newSkillSnapshot(row, files), nil
}

func detailSkillSnapshot(row db.Skill, detail SkillDetail) skillSnapshot {
	files := make([]SkillFileInput, 0, len(detail.Files))
	for _, file := range detail.Files {
		files = append(files, file.SkillFileInput)
	}
	return newSkillSnapshot(row, files)
}

// sha256 equals the content hash run claims report for the same skill bundle.
func (s skillSnapshot) sha256() string {
	bundle := protocol.SkillBundle{
		Name: s.name, Description: s.description, Content: s.content,
		Files: make([]protocol.SkillFileBundle, 0, len(s.files)),
	}
	for _, file := range s.files {
		bundle.Files = append(bundle.Files, protocol.SkillFileBundle{RelPath: file.RelPath, Content: file.Content})
	}
	return protocol.SkillBundleHash(bundle)
}

// recordSkillRevision appends after to the history of row's skill unless the
// latest revision already holds it. The caller holds the skill row lock or
// inserted the skill in the same transaction, which serializes revision
// numbers. A skill without history first gets before as its baseline, so the
// first recorded change can be undone.
func recordSkillRevision(ctx context.Context, q *db.Queries, row db.Skill, before *skillSnapshot, after skillSnapshot, write revisionWrite) error {
	hash := after.sha256()
	next := int32(1)
	latest, err := q.GetLatestSkillRevision(ctx, db.GetLatestSkillRevisionParams{WorkspaceID: row.WorkspaceID, SkillID: row.ID})
	switch {
	case err == nil:
		if latest.ContentSha256 == hash {
			return nil
		}
		next = latest.Revision + 1
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("read latest skill revision: %w", err)
	case before != nil:
		baseline := before.sha256()
		if baseline == hash {
			return nil
		}
		creator := revisionWrite{source: RevisionSourceBaseline, author: Actor{Type: ActorMember, ID: row.CreatedBy}, at: before.at}
		if err := insertSkillRevision(ctx, q, row, next, *before, baseline, creator); err != nil {
			return err
		}
		next++
	}
	return insertSkillRevision(ctx, q, row, next, after, hash, write)
}

func insertSkillRevision(ctx context.Context, q *db.Queries, row db.Skill, revision int32, snapshot skillSnapshot, hash string, write revisionWrite) error {
	files, err := json.Marshal(snapshot.files)
	if err != nil {
		return fmt.Errorf("encode skill revision files: %w", err)
	}
	err = q.InsertSkillRevision(ctx, db.InsertSkillRevisionParams{
		WorkspaceID: row.WorkspaceID, SkillID: row.ID, Revision: revision, SourceKind: write.source,
		Name: snapshot.name, Description: snapshot.description, Content: snapshot.content, Files: files,
		ContentSha256: hash, CreatedByType: write.author.Type, CreatedByID: write.author.ID, CreatedAt: write.at,
	})
	if err != nil {
		return fmt.Errorf("insert skill revision: %w", err)
	}
	return nil
}

func decodeSkillRevisionFiles(raw []byte) ([]SkillFileInput, error) {
	files := []SkillFileInput{}
	if err := json.Unmarshal(raw, &files); err != nil {
		return nil, fmt.Errorf("decode skill revision files: %w", err)
	}
	return files, nil
}

func (s *SkillService) ListRevisions(ctx context.Context, wsID, id uuid.UUID) (SkillRevisionList, error) {
	var list SkillRevisionList
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.GetSkill(ctx, db.GetSkillParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return skillNotFound(err)
		}
		current, err := readSkillSnapshot(ctx, q, row)
		if err != nil {
			return err
		}
		rows, err := q.ListSkillRevisions(ctx, db.ListSkillRevisionsParams{WorkspaceID: wsID, SkillID: id})
		if err != nil {
			return fmt.Errorf("list skill revisions: %w", err)
		}
		list = SkillRevisionList{CurrentSHA256: current.sha256(), Revisions: make([]SkillRevisionSummary, 0, len(rows))}
		for _, item := range rows {
			list.Revisions = append(list.Revisions, SkillRevisionSummary{
				ID: item.ID, Revision: item.Revision, SourceKind: item.SourceKind, Name: item.Name,
				Description: item.Description, FileCount: item.FileCount, ContentSHA256: item.ContentSha256,
				CreatedByType: item.CreatedByType, CreatedByID: item.CreatedByID, CreatedAt: item.CreatedAt,
			})
		}
		return nil
	})
	return list, err
}

func (s *SkillService) Revision(ctx context.Context, wsID, id uuid.UUID, revision int32) (SkillRevision, error) {
	var out SkillRevision
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.GetSkill(ctx, db.GetSkillParams{WorkspaceID: wsID, ID: id}); err != nil {
			return skillNotFound(err)
		}
		row, err := q.GetSkillRevision(ctx, db.GetSkillRevisionParams{WorkspaceID: wsID, SkillID: id, Revision: revision})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSkillRevisionNotFound
		}
		if err != nil {
			return fmt.Errorf("get skill revision: %w", err)
		}
		files, err := decodeSkillRevisionFiles(row.Files)
		if err != nil {
			return err
		}
		out = SkillRevision{
			SkillRevisionSummary: SkillRevisionSummary{
				ID: row.ID, Revision: row.Revision, SourceKind: row.SourceKind, Name: row.Name,
				Description: row.Description, FileCount: int32(len(files)), ContentSHA256: row.ContentSha256,
				CreatedByType: row.CreatedByType, CreatedByID: row.CreatedByID, CreatedAt: row.CreatedAt,
			},
			Content: row.Content, Files: files,
		}
		return nil
	})
	return out, err
}

// Rollback restores a revision's description, SKILL.md and supporting files
// and records the result as a new revision. The revision's name comes back
// too unless another skill has taken it since; then the current name stays.
func (s *SkillService) Rollback(ctx context.Context, wsID, id uuid.UUID, revision int32) (SkillDetail, error) {
	var detail SkillDetail
	err := s.writeNamedSkill(ctx, wsID, id, func(q *db.Queries, row db.Skill) (string, error) {
		target, err := q.GetSkillRevision(ctx, db.GetSkillRevisionParams{WorkspaceID: wsID, SkillID: id, Revision: revision})
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrSkillRevisionNotFound
		}
		if err != nil {
			return "", fmt.Errorf("get skill revision: %w", err)
		}
		files, err := decodeSkillRevisionFiles(target.Files)
		if err != nil {
			return "", err
		}
		name := target.Name
		if !strings.EqualFold(name, row.Name) {
			owner, err := q.GetSkillIDByName(ctx, db.GetSkillIDByNameParams{WorkspaceID: wsID, Name: name})
			switch {
			case err == nil && owner != id:
				name = row.Name
			case err != nil && !errors.Is(err, pgx.ErrNoRows):
				return "", fmt.Errorf("look up skill name: %w", err)
			}
		}
		content, err := EnsureSkillFrontmatter(name, target.Description, target.Content)
		if err != nil {
			return name, err
		}
		if err := validateSkillFiles(files); err != nil {
			return name, err
		}
		before, err := readSkillSnapshot(ctx, q, row)
		if err != nil {
			return name, err
		}
		restored := row
		restored.Name, restored.Description, restored.Content = name, target.Description, content
		after := newSkillSnapshot(restored, files)
		if after.sha256() == before.sha256() {
			detail, err = loadSkillDetail(ctx, q, row)
			return name, err
		}
		now := s.now()
		row, err = updateSkillRow(ctx, q, restored, now)
		if err != nil {
			return name, err
		}
		if err := q.DeleteSkillFiles(ctx, db.DeleteSkillFilesParams{WorkspaceID: wsID, SkillID: id}); err != nil {
			return name, err
		}
		detail, err = writeSkillFiles(ctx, q, row, files, now, &before,
			revisionWrite{source: RevisionSourceRollback, author: revisionAuthor(ctx, row.CreatedBy), at: now})
		return name, err
	})
	return detail, err
}
