package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

type ImportSkillResult struct {
	Action     string       `json:"action"`
	Skill      *SkillDetail `json:"skill,omitempty"`
	ExistingID *uuid.UUID   `json:"existing_id,omitempty"`
}

func checkSkillConflictPolicy(policy string) error {
	switch policy {
	case "", "abort", "overwrite", "rename", "skip":
		return nil
	default:
		return ErrValidation{Field: "on_conflict", Message: "expected abort, overwrite, rename, or skip"}
	}
}

func validateSkillBundle(bundle *SkillImportBundle) error {
	switch bundle.SourceKind {
	case "", "manual":
		bundle.SourceKind = "manual"
	case "upload", "github", "runtime":
	default:
		return InvalidEnumError("source_kind", bundle.SourceKind, AllowedSkillSources...)
	}
	content, err := EnsureSkillFrontmatter(bundle.Name, bundle.Description, bundle.Content)
	if err != nil {
		return err
	}
	bundle.Content = content
	return validateSkillFiles(bundle.Files)
}

// ImportBundle is shared by manual creation, uploads, GitHub and runtime copies.
func (s *SkillService) ImportBundle(ctx context.Context, wsID, actorID uuid.UUID, bundle SkillImportBundle, onConflict string) (ImportSkillResult, error) {
	if err := checkSkillConflictPolicy(onConflict); err != nil {
		return ImportSkillResult{}, err
	}
	if err := validateSkillBundle(&bundle); err != nil {
		return ImportSkillResult{}, err
	}

	var result ImportSkillResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		result, err = importSkill(ctx, s.q.WithTx(tx), wsID, actorID, bundle, s.now(), onConflict)
		return err
	})
	if err != nil {
		return ImportSkillResult{}, err
	}
	if result.Skill != nil {
		s.changed(ctx, wsID, result.Skill.ID)
	}
	return result, nil
}

func importSkill(ctx context.Context, q *db.Queries, wsID, actorID uuid.UUID, bundle SkillImportBundle, now time.Time, policy string) (ImportSkillResult, error) {
	input := db.InsertSkillParams{
		WorkspaceID: wsID, Name: bundle.Name, Description: bundle.Description, Content: bundle.Content,
		SourceKind: bundle.SourceKind, SourceUrl: bundle.SourceURL, SourceRef: bundle.SourceRef,
		AutoBind: bundle.AutoBind, CreatedBy: actorID, CreatedAt: now,
	}
	write := revisionWrite{source: RevisionSourceImport, author: revisionAuthor(ctx, actorID), at: now}
	if bundle.SourceKind == "manual" {
		write.source = RevisionSourceCreate
	}
	action := "created"
	for next := 2; ; {
		row, err := q.InsertSkill(ctx, input)
		if err == nil {
			return finishSkillImport(ctx, q, row, bundle.Files, now, action, nil, write)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return ImportSkillResult{}, fmt.Errorf("insert skill: %w", err)
		}
		switch policy {
		case "rename":
			suffix := "-" + strconv.Itoa(next)
			base := bundle.Name[:min(len(bundle.Name), 64-len(suffix))]
			input.Name = strings.TrimRight(base, "-") + suffix
			input.Content, err = EnsureSkillFrontmatter(input.Name, bundle.Description, bundle.Content)
			if err != nil {
				return ImportSkillResult{}, err
			}
			next++
			action = "renamed"
		case "overwrite":
			row, err = q.LockSkillByNameForWrite(ctx, db.LockSkillByNameForWriteParams{WorkspaceID: wsID, Name: input.Name})
			if errors.Is(err, pgx.ErrNoRows) {
				continue // The conflicting skill was deleted or renamed.
			}
			if err != nil {
				return ImportSkillResult{}, err
			}
			before, err := readSkillSnapshot(ctx, q, row)
			if err != nil {
				return ImportSkillResult{}, err
			}
			row, err = replaceSkill(ctx, q, row, bundle, now)
			if err != nil {
				return ImportSkillResult{}, err
			}
			write.source = RevisionSourceImport
			return finishSkillImport(ctx, q, row, bundle.Files, now, "overwritten", &before, write)
		default:
			id, err := q.GetSkillIDByName(ctx, db.GetSkillIDByNameParams{WorkspaceID: wsID, Name: input.Name})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return ImportSkillResult{}, err
			}
			if policy == "skip" {
				return ImportSkillResult{Action: "skipped", ExistingID: &id}, nil
			}
			return ImportSkillResult{}, ErrSkillNameConflict{ExistingID: id, Name: input.Name}
		}
	}
}

func replaceSkill(ctx context.Context, q *db.Queries, row db.Skill, bundle SkillImportBundle, now time.Time) (db.Skill, error) {
	row.Name, row.Description, row.Content = bundle.Name, bundle.Description, bundle.Content
	row.SourceKind, row.SourceUrl, row.SourceRef = bundle.SourceKind, bundle.SourceURL, bundle.SourceRef
	if bundle.AutoBind {
		row.AutoBind = true
	}
	updated, err := updateSkillRow(ctx, q, row, now)
	if err != nil {
		return db.Skill{}, err
	}
	err = q.DeleteSkillFiles(ctx, db.DeleteSkillFilesParams{WorkspaceID: row.WorkspaceID, SkillID: row.ID})
	return updated, err
}

func finishSkillImport(ctx context.Context, q *db.Queries, row db.Skill, files []SkillFileInput, now time.Time, action string,
	before *skillSnapshot, write revisionWrite) (ImportSkillResult, error) {
	detail, err := writeSkillFiles(ctx, q, row, files, now, before, write)
	if err != nil {
		return ImportSkillResult{}, err
	}
	return ImportSkillResult{Action: action, Skill: &detail}, nil
}

// writeSkillFiles stores the supporting files of a skill whose old files the
// caller has removed, then records the resulting state as a revision.
func writeSkillFiles(ctx context.Context, q *db.Queries, row db.Skill, files []SkillFileInput, now time.Time,
	before *skillSnapshot, write revisionWrite) (SkillDetail, error) {
	for _, file := range files {
		if _, err := putSkillFile(ctx, q, row.WorkspaceID, row.ID, file, now); err != nil {
			return SkillDetail{}, fmt.Errorf("write skill file: %w", err)
		}
	}
	detail, err := loadSkillDetail(ctx, q, row)
	if err != nil {
		return SkillDetail{}, err
	}
	if err := recordSkillRevision(ctx, q, row, before, detailSkillSnapshot(row, detail), write); err != nil {
		return SkillDetail{}, err
	}
	return detail, nil
}

func readSkillBytes(r io.Reader, limit int64, field string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", field, err)
	}
	if int64(len(data)) > limit {
		return nil, ErrValidation{Field: field, Message: "skill upload or file exceeds its size limit"}
	}
	return data, nil
}

const maxSkillZIPEntries = 2048

// archive/zip allocates from the advertised count, then reads every
// consecutive central directory header regardless of that count.
func checkSkillZIPDirectory(archive []byte) error {
	const (
		endLen       = 22
		endSig       = 0x06054b50
		locatorLen   = 20
		locatorSig   = 0x07064b50
		end64Len     = 56
		end64Sig     = 0x06064b50
		directoryLen = 46
		directorySig = 0x02014b50
	)
	le := binary.LittleEndian
	minEnd := max(0, len(archive)-65*1024)
	end := len(archive) - endLen
	for end >= minEnd && le.Uint32(archive[end:]) != endSig {
		end--
	}
	if end < minEnd || int(le.Uint16(archive[end+20:])) > len(archive)-end-endLen {
		return zip.ErrFormat
	}

	records := uint64(le.Uint16(archive[end+10:]))
	size := uint64(le.Uint32(archive[end+12:]))
	offset := uint64(le.Uint32(archive[end+16:]))
	if records == 0xffff || size == 0xffffffff || offset == 0xffffffff {
		locator := end - locatorLen
		if locator < end64Len || le.Uint32(archive[locator:]) != locatorSig ||
			le.Uint32(archive[locator+4:]) != 0 || le.Uint32(archive[locator+16:]) != 1 {
			return zip.ErrFormat
		}
		end64 := le.Uint64(archive[locator+8:])
		if end64 > uint64(locator-end64Len) || le.Uint32(archive[int(end64):]) != end64Sig {
			return zip.ErrFormat
		}
		end = int(end64)
		records = le.Uint64(archive[end+32:])
		size = le.Uint64(archive[end+40:])
		offset = le.Uint64(archive[end+48:])
	}
	if size > uint64(end) || offset > uint64(len(archive)) {
		return zip.ErrFormat
	}

	start := end - int(size)
	// Go also tries the raw offset when it detects an archive preamble.
	// Scan both possible starts and read past the declared size if headers continue.
	for i, candidate := range [2]int{start, int(offset)} {
		if i == 1 && candidate >= start {
			break
		}
		count := 0
		for pos := candidate; len(archive)-pos >= directoryLen && le.Uint32(archive[pos:]) == directorySig; {
			count++
			if count > maxSkillZIPEntries {
				return ErrValidation{Field: "archive", Message: "ZIP has more than 2048 central directory entries"}
			}
			pos += directoryLen + int(le.Uint16(archive[pos+28:])) +
				int(le.Uint16(archive[pos+30:])) + int(le.Uint16(archive[pos+32:]))
		}
	}
	if records > maxSkillZIPEntries {
		return zip.ErrFormat
	}
	return nil
}

func ParseSkillZIP(archive []byte, name, description string) (SkillImportBundle, error) {
	invalid := ErrValidation{Field: "archive", Message: "expected a ZIP with regular files and one SKILL.md root"}
	if len(archive) > MaxSkillUploadBytes {
		return SkillImportBundle{}, invalid
	}
	if err := checkSkillZIPDirectory(archive); err != nil {
		if errors.Is(err, zip.ErrFormat) {
			return SkillImportBundle{}, invalid
		}
		return SkillImportBundle{}, err
	}
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil || len(z.File) > maxSkillZIPEntries {
		return SkillImportBundle{}, invalid
	}
	paths := make(map[string]skillPathEntry)
	entries := make([]*zip.File, 0, min(len(z.File), MaxSkillFiles+1))
	var declared uint64
	for _, f := range z.File {
		mode := f.Mode()
		if mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return SkillImportBundle{}, invalid
		}
		mode = mode.Type()
		path := f.Name
		if mode == os.ModeDir {
			path = strings.TrimSuffix(path, "/")
		} else if mode != 0 {
			return SkillImportBundle{}, invalid
		}
		if err := validateSkillPath(path); err != nil {
			return SkillImportBundle{}, err
		}
		if err := addSkillPath(paths, path, mode == os.ModeDir); err != nil {
			return SkillImportBundle{}, err
		}
		if mode == os.ModeDir {
			if f.UncompressedSize64 != 0 {
				return SkillImportBundle{}, invalid
			}
			continue
		}
		if f.UncompressedSize64 > MaxSkillFileBytes || len(entries) == MaxSkillFiles+1 {
			return SkillImportBundle{}, invalid
		}
		declared += f.UncompressedSize64
		if declared > maxSkillBundleBytes {
			return SkillImportBundle{}, invalid
		}
		entries = append(entries, f)
	}
	files := make([]SkillFileInput, 0, len(entries))
	remaining := int64(maxSkillBundleBytes)
	for _, f := range entries {
		r, err := f.Open()
		if err != nil {
			return SkillImportBundle{}, invalid
		}
		data, err := readSkillBytes(r, min(MaxSkillFileBytes, remaining), "archive")
		r.Close()
		if err != nil {
			return SkillImportBundle{}, invalid
		}
		remaining -= int64(len(data))
		files = append(files, SkillFileInput{RelPath: f.Name, Content: string(data)})
	}
	bundle, root, err := uploadedSkillBundle(files, name, description)
	if err != nil {
		return SkillImportBundle{}, err
	}
	if root != "" {
		for _, entry := range paths {
			if entry.path != strings.TrimSuffix(root, "/") && !strings.HasPrefix(entry.path, root) {
				return SkillImportBundle{}, invalid
			}
		}
	}
	return bundle, nil
}

func ParseSkillUpload(files []SkillFileInput, name, description string) (SkillImportBundle, error) {
	bundle, _, err := uploadedSkillBundle(files, name, description)
	return bundle, err
}

func uploadedSkillBundle(files []SkillFileInput, name, description string) (SkillImportBundle, string, error) {
	invalid := ErrValidation{Field: "files", Message: "expected a single SKILL.md at the root or inside one wrapper directory"}
	index := -1
	root := ""
	for i, file := range files {
		prefix, suffix, nested := strings.Cut(file.RelPath, "/")
		switch {
		case file.RelPath == "SKILL.md":
			prefix = ""
		case nested && suffix == "SKILL.md":
			prefix += "/"
		default:
			continue
		}
		if index != -1 {
			return SkillImportBundle{}, "", invalid
		}
		index, root = i, prefix
	}
	if index < 0 {
		return SkillImportBundle{}, "", invalid
	}
	bundle := SkillImportBundle{SourceKind: "upload", Name: name, Description: description, Content: files[index].Content}
	for i, file := range files {
		if err := validateSkillPath(file.RelPath); err != nil {
			return SkillImportBundle{}, "", err
		}
		if i != index {
			if !strings.HasPrefix(file.RelPath, root) {
				return SkillImportBundle{}, "", invalid
			}
			file.RelPath = strings.TrimPrefix(file.RelPath, root)
			bundle.Files = append(bundle.Files, file)
		}
	}
	if err := completeImportedSkill(&bundle); err != nil {
		return SkillImportBundle{}, "", err
	}
	return bundle, root, nil
}

func completeImportedSkill(bundle *SkillImportBundle) error {
	if err := skillText("content", bundle.Content); err != nil {
		return err
	}
	meta, err := parseSkillFrontmatter(bundle.Content)
	if err != nil {
		return err
	}
	if bundle.Name == "" {
		bundle.Name = meta.name
	}
	if bundle.Description == "" {
		bundle.Description = meta.description
	}
	return validateSkillBundle(bundle)
}
