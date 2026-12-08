package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	db "baton/server/pkg/db/generated"
)

const (
	MaxSkillFileBytes       = 1 << 20
	MaxSkillFiles           = 512
	MaxSkillSupportingBytes = 8 << 20
	MaxSkillUploadBytes     = 16 << 20
	maxSkillBundleBytes     = MaxSkillFileBytes + MaxSkillSupportingBytes
)

var (
	ErrSkillNotFound      = errors.New("skill not found")
	ErrSkillFileExists    = errors.New("skill file already exists")
	ErrSkillFileNotFound  = errors.New("skill file not found")
	ErrSkillStaleRevision = errors.New("skill changed during refresh, retry the request")
	skillNamePattern      = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	drivePrefix           = regexp.MustCompile(`^[a-zA-Z]:`)
)

type ErrSkillNameConflict struct {
	ExistingID uuid.UUID
	Name       string
}

func (e ErrSkillNameConflict) Error() string { return "a skill already uses this name" }

type SkillFileInput struct {
	RelPath string `json:"rel_path"`
	Content string `json:"content"`
}

type UpsertSkillFileInput struct {
	SkillFileInput
	CreateOnly bool
}

type SkillImportBundle struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Content     string           `json:"content"`
	Files       []SkillFileInput `json:"files"`
	AutoBind    bool             `json:"auto_bind"`
	SourceKind  string           `json:"-"`
	SourceURL   string           `json:"-"`
	SourceRef   string           `json:"-"`
}

type SkillPatch struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Content     *string `json:"content"`
	AutoBind    *bool   `json:"auto_bind"`
}

type SkillSummary struct {
	ID          uuid.UUID `json:"id"`
	WorkspaceID uuid.UUID `json:"workspace_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	SourceKind  string    `json:"source_kind"`
	SourceURL   string    `json:"source_url"`
	SourceRef   string    `json:"source_ref"`
	AutoBind    bool      `json:"auto_bind"`
	CreatedBy   uuid.UUID `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type SkillDetail struct {
	SkillSummary
	Content string      `json:"content"`
	Files   []SkillFile `json:"files"`
}

type SkillFile struct {
	SkillFileInput
	ID        uuid.UUID `json:"id"`
	SizeBytes int32     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AgentSkillBinding struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	AgentID     uuid.UUID `json:"agent_id"`
	SkillID     uuid.UUID `json:"skill_id"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type AgentSkill struct {
	AgentSkillBinding
	Name        string `json:"name"`
	Description string `json:"description"`
	SourceKind  string `json:"source_kind"`
	AutoBind    bool   `json:"auto_bind"`
}

type SkillService struct {
	eventSource
	pool             *pgxpool.Pool
	q                *db.Queries
	now              func() time.Time
	GitHubHTTPClient *http.Client
	GitHubAPIBase    string
}

func NewSkillService(pool *pgxpool.Pool, q *db.Queries, now func() time.Time) *SkillService {
	return &SkillService{pool: pool, q: q, now: now}
}

func skillText(field, content string) error {
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) || len(content) > MaxSkillFileBytes {
		return ErrValidation{Field: field, Message: "file must be UTF-8 text without NUL bytes and at most 1 MiB"}
	}
	return nil
}

func validateSkillPath(path string) error {
	// Keep indexed relative paths below PostgreSQL's B-tree entry limit.
	if path != "" && len(path) <= 2048 && utf8.ValidString(path) && !strings.ContainsRune(path, '\\') &&
		!strings.ContainsFunc(path, unicode.IsControl) && !drivePrefix.MatchString(path) {
		for part := range strings.SplitSeq(path, "/") {
			if part == "" || part == "." || part == ".." {
				return ErrValidation{Field: "files", Message: "invalid relative file path"}
			}
		}
		return nil
	}
	return ErrValidation{Field: "files", Message: "invalid relative file path"}
}

type skillPathEntry struct {
	path      string
	directory bool
	explicit  bool
}

func skillPathKey(path string) string {
	// Decompose before folding so combining marks are ordered before they change case.
	return norm.NFC.String(cases.Fold().String(norm.NFD.String(path)))
}

// Check directory prefixes and case aliases before a bundle is materialized on disk.
func addSkillPath(paths map[string]skillPathEntry, path string, directory bool) error {
	for prefix, explicit := path, true; prefix != ""; explicit = false {
		key := skillPathKey(prefix)
		dir := directory || !explicit
		previous, exists := paths[key]
		if exists && (previous.path != prefix || !previous.directory || !dir || previous.explicit && explicit) {
			return ErrValidation{Field: "files", Message: "duplicate or overlapping file paths"}
		}
		paths[key] = skillPathEntry{path: prefix, directory: dir, explicit: previous.explicit || explicit}
		end := strings.LastIndexByte(prefix, '/')
		if end < 0 {
			break
		}
		prefix = prefix[:end]
	}
	return nil
}

func validateSkillFiles(files []SkillFileInput) error {
	if len(files) > MaxSkillFiles {
		return ErrValidation{Field: "files", Message: "at most 512 supporting files are allowed"}
	}
	paths := map[string]skillPathEntry{"skill.md": {path: "SKILL.md", explicit: true}}
	total := 0
	for _, file := range files {
		if err := validateSkillPath(file.RelPath); err != nil {
			return err
		}
		if err := addSkillPath(paths, file.RelPath, false); err != nil {
			return err
		}
		if err := skillText("files", file.Content); err != nil {
			return err
		}
		total += len(file.Content)
		if total > MaxSkillSupportingBytes {
			return ErrValidation{Field: "files", Message: "supporting files exceed 8 MiB"}
		}
	}
	return nil
}

func skillSummary(row db.Skill) SkillSummary {
	return SkillSummary{
		ID: row.ID, WorkspaceID: row.WorkspaceID, Name: row.Name, Description: row.Description,
		SourceKind: row.SourceKind, SourceURL: row.SourceUrl, SourceRef: row.SourceRef, AutoBind: row.AutoBind,
		CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func skillFile(row db.SkillFile) SkillFile {
	return SkillFile{
		SkillFileInput: SkillFileInput{RelPath: row.RelPath, Content: row.Content},
		ID:             row.ID, SizeBytes: row.SizeBytes, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func skillDetail(row db.Skill, files []db.SkillFile) SkillDetail {
	out := SkillDetail{SkillSummary: skillSummary(row), Content: row.Content, Files: make([]SkillFile, 0, len(files))}
	for _, file := range files {
		out.Files = append(out.Files, skillFile(file))
	}
	return out
}

func (s *SkillService) List(ctx context.Context, wsID uuid.UUID) ([]SkillSummary, error) {
	rows, err := s.q.ListSkills(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	out := make([]SkillSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, SkillSummary{
			ID: row.ID, WorkspaceID: row.WorkspaceID, Name: row.Name, Description: row.Description,
			SourceKind: row.SourceKind, SourceURL: row.SourceUrl, SourceRef: row.SourceRef, AutoBind: row.AutoBind,
			CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
	}
	return out, nil
}

func (s *SkillService) Get(ctx context.Context, wsID, id uuid.UUID) (SkillDetail, error) {
	var detail SkillDetail
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.GetSkill(ctx, db.GetSkillParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return skillNotFound(err)
		}
		detail, err = loadSkillDetail(ctx, q, row)
		return err
	})
	return detail, err
}

func loadSkillDetail(ctx context.Context, q *db.Queries, row db.Skill) (SkillDetail, error) {
	files, err := q.ListSkillFiles(ctx, db.ListSkillFilesParams{WorkspaceID: row.WorkspaceID, SkillID: row.ID})
	if err != nil {
		return SkillDetail{}, fmt.Errorf("list skill files: %w", err)
	}
	return skillDetail(row, files), nil
}

func skillNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSkillNotFound
	}
	return err
}

func (s *SkillService) changed(ctx context.Context, wsID, id uuid.UUID) {
	s.publishByContext(ctx, wsID, EventSkillChanged, id)
}

func (s *SkillService) writeLocked(ctx context.Context, wsID, id uuid.UUID, f func(*db.Queries, db.Skill) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.LockSkillForWrite(ctx, db.LockSkillForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return skillNotFound(err)
		}
		return f(q, row)
	})
	if err == nil {
		s.changed(ctx, wsID, id)
	}
	return err
}

// writeNamedSkill retries a rolled-back write if its conflicting name has
// already disappeared by the time it can be looked up.
func (s *SkillService) writeNamedSkill(ctx context.Context, wsID, id uuid.UUID, f func(*db.Queries, db.Skill) (string, error)) error {
	const maxRetries = 3
	for attempt := 0; ; attempt++ {
		var name string
		err := s.writeLocked(ctx, wsID, id, func(q *db.Queries, row db.Skill) error {
			var err error
			name, err = f(q, row)
			return err
		})
		var violation *pgconn.PgError
		if !errors.As(err, &violation) || violation.Code != "23505" || violation.ConstraintName != "skills_workspace_name_idx" {
			return err
		}
		existingID, lookupErr := s.q.GetSkillIDByName(ctx, db.GetSkillIDByNameParams{WorkspaceID: wsID, Name: name})
		switch {
		case errors.Is(lookupErr, pgx.ErrNoRows):
			if attempt == maxRetries {
				return fmt.Errorf("skill name conflict disappeared after %d retries: %w", maxRetries, err)
			}
		case lookupErr != nil:
			return fmt.Errorf("look up conflicting skill: %w", lookupErr)
		case existingID == uuid.Nil:
			return errors.New("conflicting skill has an empty ID")
		default:
			return ErrSkillNameConflict{ExistingID: existingID, Name: name}
		}
	}
}

func (s *SkillService) Update(ctx context.Context, wsID, id uuid.UUID, patch SkillPatch) (SkillDetail, error) {
	var detail SkillDetail
	err := s.writeNamedSkill(ctx, wsID, id, func(q *db.Queries, row db.Skill) (string, error) {
		name, description, content, autoBind := row.Name, row.Description, row.Content, row.AutoBind
		if patch.Name != nil {
			name = *patch.Name
		}
		if patch.Description != nil {
			description = *patch.Description
		}
		if patch.Content != nil {
			content = *patch.Content
		}
		if patch.AutoBind != nil {
			autoBind = *patch.AutoBind
		}
		content, err := EnsureSkillFrontmatter(name, description, content)
		if err != nil {
			return name, err
		}
		before, err := readSkillSnapshot(ctx, q, row)
		if err != nil {
			return name, err
		}
		now := s.now()
		row.Name, row.Description, row.Content, row.AutoBind = name, description, content, autoBind
		row, err = updateSkillRow(ctx, q, row, now)
		if err != nil {
			return name, err
		}
		detail, err = loadSkillDetail(ctx, q, row)
		if err != nil {
			return name, err
		}
		return name, recordSkillRevision(ctx, q, row, &before, detailSkillSnapshot(row, detail),
			revisionWrite{source: RevisionSourceUpdate, author: revisionAuthor(ctx, row.CreatedBy), at: now})
	})
	return detail, err
}

func updateSkillRow(ctx context.Context, q *db.Queries, row db.Skill, now time.Time) (db.Skill, error) {
	return q.UpdateSkill(ctx, db.UpdateSkillParams{
		WorkspaceID: row.WorkspaceID, ID: row.ID, Name: row.Name, Description: row.Description, Content: row.Content,
		SourceKind: row.SourceKind, SourceUrl: row.SourceUrl, SourceRef: row.SourceRef, AutoBind: row.AutoBind, UpdatedAt: now,
	})
}

func (s *SkillService) DeleteSkill(ctx context.Context, wsID, id uuid.UUID) error {
	return s.writeLocked(ctx, wsID, id, func(q *db.Queries, _ db.Skill) error {
		if err := q.DeleteSkillFiles(ctx, db.DeleteSkillFilesParams{WorkspaceID: wsID, SkillID: id}); err != nil {
			return err
		}
		if err := q.DeleteSkillBindings(ctx, db.DeleteSkillBindingsParams{WorkspaceID: wsID, SkillID: id}); err != nil {
			return err
		}
		if err := q.DeleteSkillRevisions(ctx, db.DeleteSkillRevisionsParams{WorkspaceID: wsID, SkillID: id}); err != nil {
			return err
		}
		return q.DeleteSkill(ctx, db.DeleteSkillParams{WorkspaceID: wsID, ID: id})
	})
}

func putSkillFile(ctx context.Context, q *db.Queries, wsID, id uuid.UUID, file SkillFileInput, now time.Time) (db.SkillFile, error) {
	return q.UpsertSkillFile(ctx, db.UpsertSkillFileParams{
		WorkspaceID: wsID, SkillID: id, RelPath: file.RelPath, Content: file.Content,
		SizeBytes: int32(len(file.Content)), CreatedAt: now,
	})
}

func (s *SkillService) PutFile(ctx context.Context, wsID, id uuid.UUID, input UpsertSkillFileInput) (SkillFile, error) {
	var saved db.SkillFile
	err := s.writeLocked(ctx, wsID, id, func(q *db.Queries, skill db.Skill) error {
		before, err := readSkillSnapshot(ctx, q, skill)
		if err != nil {
			return err
		}
		file := input.SkillFileInput
		if err := validateSkillPath(file.RelPath); err != nil {
			return err
		}
		key := skillPathKey(file.RelPath)
		files := []SkillFileInput{file}
		for _, existing := range before.files {
			if input.CreateOnly && skillPathKey(existing.RelPath) == key {
				return ErrSkillFileExists
			}
			if existing.RelPath != file.RelPath {
				files = append(files, existing)
			}
		}
		if err := validateSkillFiles(files); err != nil {
			return err
		}
		now := s.now()
		saved, err = putSkillFile(ctx, q, wsID, id, file, now)
		if err != nil {
			return err
		}
		if err := q.TouchSkill(ctx, db.TouchSkillParams{WorkspaceID: wsID, ID: id, UpdatedAt: now}); err != nil {
			return err
		}
		return recordSkillRevision(ctx, q, skill, &before, newSkillSnapshot(skill, files),
			revisionWrite{source: RevisionSourceUpdate, author: revisionAuthor(ctx, skill.CreatedBy), at: now})
	})
	return skillFile(saved), err
}

func (s *SkillService) DeleteFile(ctx context.Context, wsID, id uuid.UUID, path string) error {
	if err := validateSkillPath(path); err != nil {
		return err
	}
	return s.writeLocked(ctx, wsID, id, func(q *db.Queries, skill db.Skill) error {
		before, err := readSkillSnapshot(ctx, q, skill)
		if err != nil {
			return err
		}
		count, err := q.DeleteSkillFile(ctx, db.DeleteSkillFileParams{WorkspaceID: wsID, SkillID: id, RelPath: path})
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrSkillFileNotFound
		}
		now := s.now()
		if err := q.TouchSkill(ctx, db.TouchSkillParams{WorkspaceID: wsID, ID: id, UpdatedAt: now}); err != nil {
			return err
		}
		remaining := slices.DeleteFunc(slices.Clone(before.files), func(file SkillFileInput) bool { return file.RelPath == path })
		return recordSkillRevision(ctx, q, skill, &before, newSkillSnapshot(skill, remaining),
			revisionWrite{source: RevisionSourceUpdate, author: revisionAuthor(ctx, skill.CreatedBy), at: now})
	})
}

func (s *SkillService) BindSkill(ctx context.Context, wsID, agentID, skillID uuid.UUID, enabled bool) (AgentSkillBinding, error) {
	var binding db.AgentSkill
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockAgentForSkillBinding(ctx, db.LockAgentForSkillBindingParams{WorkspaceID: wsID, ID: agentID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAgentNotFound
			}
			return err
		}
		if _, err := q.LockSkillForBinding(ctx, db.LockSkillForBindingParams{WorkspaceID: wsID, ID: skillID}); err != nil {
			return skillNotFound(err)
		}
		var err error
		binding, err = q.UpsertAgentSkill(ctx, db.UpsertAgentSkillParams{
			WorkspaceID: wsID, AgentID: agentID, SkillID: skillID, Enabled: enabled, CreatedAt: s.now(),
		})
		return err
	})
	if err == nil {
		s.changed(ctx, wsID, skillID)
	}
	return AgentSkillBinding(binding), err
}

func (s *SkillService) UnbindSkill(ctx context.Context, wsID, agentID, skillID uuid.UUID) error {
	if _, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAgentNotFound
		}
		return err
	}
	count, err := s.q.DeleteAgentSkill(ctx, db.DeleteAgentSkillParams{WorkspaceID: wsID, AgentID: agentID, SkillID: skillID})
	if err == nil && count != 0 {
		s.changed(ctx, wsID, skillID)
	}
	return err
}

func (s *SkillService) ListAgentSkills(ctx context.Context, wsID, agentID uuid.UUID) ([]AgentSkill, error) {
	if _, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	rows, err := s.q.ListAgentSkillBindings(ctx, db.ListAgentSkillBindingsParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, err
	}
	out := make([]AgentSkill, 0, len(rows))
	for _, row := range rows {
		out = append(out, AgentSkill{
			AgentSkillBinding: AgentSkillBinding(row.AgentSkill),
			Name:              row.Name, Description: row.Description, SourceKind: row.SourceKind, AutoBind: row.AutoBind,
		})
	}
	return out, nil
}

// LoadEnabledAgentSkills reads through the caller's execution-bundle snapshot.
func LoadEnabledAgentSkills(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID) ([]SkillDetail, error) {
	rows, err := q.ListEnabledAgentSkills(ctx, db.ListEnabledAgentSkillsParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []SkillDetail{}, nil
	}
	skillIDs := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		skillIDs[i] = row.ID
	}
	fileRows, err := q.ListSkillFilesBySkillIDs(ctx, db.ListSkillFilesBySkillIDsParams{
		WorkspaceID: wsID,
		SkillIds:    skillIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("list skill files: %w", err)
	}
	filesBySkill := make(map[uuid.UUID][]db.SkillFile, len(rows))
	for _, f := range fileRows {
		filesBySkill[f.SkillID] = append(filesBySkill[f.SkillID], f)
	}
	out := make([]SkillDetail, 0, len(rows))
	for _, row := range rows {
		out = append(out, skillDetail(row, filesBySkill[row.ID]))
	}
	return out, nil
}
