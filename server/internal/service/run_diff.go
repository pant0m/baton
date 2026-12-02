package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const (
	maxRunDiffFiles         = 500
	maxRunDiffRawPatchBytes = 512 << 10
)

var diffSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{30,})\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{20,}\b`),
	regexp.MustCompile(`\bbat_(?:run_|whk_|setup_)?[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA |[A-Z ]*)?PRIVATE KEY-----(?:[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----)?`),
}

type RunDiffView struct {
	Cumulative     bool                   `json:"cumulative,omitempty"`
	MachineID      string                 `json:"machine_id,omitempty"`
	Directory      string                 `json:"directory,omitempty"`
	TargetBranch   string                 `json:"target_branch,omitempty"`
	RunID          uuid.UUID              `json:"run_id"`
	BaseSHA        string                 `json:"base_sha"`
	HeadSHA        string                 `json:"head_sha"`
	BranchName     string                 `json:"branch_name"`
	Files          []protocol.RunDiffFile `json:"files"`
	PatchText      string                 `json:"patch_text"`
	Truncated      bool                   `json:"truncated"`
	SecretRedacted bool                   `json:"secret_redacted"`
	TotalAdditions int                    `json:"total_additions"`
	TotalDeletions int                    `json:"total_deletions"`
	CreatedAt      time.Time              `json:"created_at"`
}

func decodeRunDiffView(row db.RunDiff) RunDiffView {
	files := []protocol.RunDiffFile{}
	if len(row.FilesJson) > 0 {
		var parsed []protocol.RunDiffFile
		if err := json.Unmarshal(row.FilesJson, &parsed); err == nil && parsed != nil {
			files = parsed
		}
	}
	return RunDiffView{Cumulative: row.Cumulative, MachineID: row.MachineID, Directory: row.Directory, TargetBranch: row.TargetBranch,
		RunID:          row.RunID,
		BaseSHA:        row.BaseSha,
		HeadSHA:        row.HeadSha,
		BranchName:     row.BranchName,
		Files:          files,
		PatchText:      row.PatchText,
		Truncated:      row.Truncated,
		SecretRedacted: row.SecretRedacted,
		TotalAdditions: int(row.TotalAdditions),
		TotalDeletions: int(row.TotalDeletions),
		CreatedAt:      row.CreatedAt,
	}
}

func validateDiffFilePath(raw, field string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" || len(path) > 512 || !utf8.ValidString(path) ||
		strings.HasPrefix(path, "/") || strings.ContainsRune(path, '\\') ||
		strings.ContainsFunc(path, unicode.IsControl) {
		return "", ErrValidation{Field: field, Message: "file path must be a relative UTF-8 path of at most 512 bytes without path traversal"}
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || part == "." || part == ".." {
			return "", ErrValidation{Field: field, Message: "file path must not contain empty, '.' or '..' segments"}
		}
	}
	return path, nil
}

func truncateUTF8Bytes(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func redactDiffSecrets(patch string) (string, bool) {
	redacted := false
	out := patch
	for _, pat := range diffSecretPatterns {
		if pat.MatchString(out) {
			out = pat.ReplaceAllString(out, "[REDACTED]")
			redacted = true
		}
	}
	return out, redacted
}

func (s *RunService) UploadDiff(ctx context.Context, wsID, ownerUserID, runID uuid.UUID, req protocol.UploadRunDiffRequest) (protocol.UploadRunDiffResponse, error) {
	if ownerUserID == uuid.Nil {
		return protocol.UploadRunDiffResponse{}, ErrRuntimeForbidden
	}
	req.BaseSHA = strings.TrimSpace(req.BaseSHA)
	if !validRunGitRef(req.BaseSHA, 128) {
		return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "base_sha", Message: "invalid base_sha"}
	}
	req.HeadSHA = strings.TrimSpace(req.HeadSHA)
	if !validRunGitRef(req.HeadSHA, 128) {
		return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "head_sha", Message: "invalid head_sha"}
	}
	req.BranchName = strings.TrimSpace(req.BranchName)
	if !validRunGitRef(req.BranchName, 256) {
		return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "branch_name", Message: "invalid branch_name"}
	}
	if len(req.Files) > maxRunDiffFiles {
		return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "files", Message: "at most 500 diff files are allowed"}
	}
	if req.TotalAdditions < 0 || req.TotalDeletions < 0 {
		return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "total_additions", Message: "line counts must be non-negative"}
	}
	if strings.ContainsRune(req.PatchText, 0) {
		return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "patch_text", Message: "patch text must not contain NUL bytes"}
	}
	if len(req.PatchText) > maxRunDiffRawPatchBytes {
		return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "patch_text", Message: "patch text exceeds 512 KiB maximum"}
	}

	files := make([]protocol.RunDiffFile, 0, len(req.Files))
	var sumAdd, sumDel int
	for _, f := range req.Files {
		cleanPath, err := validateDiffFilePath(f.Path, "files")
		if err != nil {
			return protocol.UploadRunDiffResponse{}, err
		}
		status := strings.ToUpper(strings.TrimSpace(f.Status))
		if status == "" {
			status = "M"
		}
		switch status {
		case "A", "M", "D", "R":
		default:
			return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "files", Message: "file status must be A, M, D, or R"}
		}
		if f.Additions < 0 || f.Deletions < 0 {
			return protocol.UploadRunDiffResponse{}, ErrValidation{Field: "files", Message: "file additions and deletions must be non-negative"}
		}
		sumAdd += f.Additions
		sumDel += f.Deletions
		files = append(files, protocol.RunDiffFile{
			Path:      cleanPath,
			Status:    status,
			Additions: f.Additions,
			Deletions: f.Deletions,
			Binary:    f.Binary,
		})
	}
	totalAdd := req.TotalAdditions
	totalDel := req.TotalDeletions
	if totalAdd == 0 && sumAdd > 0 {
		totalAdd = sumAdd
	}
	if totalDel == 0 && sumDel > 0 {
		totalDel = sumDel
	}

	patchText := strings.ToValidUTF8(req.PatchText, "\uFFFD")
	patchText, scrubbed := redactDiffSecrets(patchText)
	secretRedacted := req.SecretRedacted || scrubbed
	patchText, wasTruncated := truncateUTF8Bytes(patchText, protocol.MaxRunDiffPatchBytes)
	truncated := req.Truncated || wasTruncated

	filesJSON, err := json.Marshal(files)
	if err != nil {
		return protocol.UploadRunDiffResponse{}, fmt.Errorf("encode diff files: %w", err)
	}

	var saved db.RunDiff
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		run, err := lockDaemonRun(ctx, q, wsID, ownerUserID, runID, req.RuntimeID, req.Generation)
		if err != nil {
			return err
		}
		if !activeRun(run.Status) && run.Status != "completed" {
			return ErrRunNotActive
		}
		saved, err = q.UpsertRunDiff(ctx, db.UpsertRunDiffParams{Cumulative: req.Cumulative, MachineID: req.MachineID, Directory: req.Directory, TargetBranch: req.TargetBranch,
			RunID:          run.ID,
			WorkspaceID:    wsID,
			IssueID:        run.IssueID,
			BaseSha:        req.BaseSHA,
			HeadSha:        req.HeadSHA,
			BranchName:     req.BranchName,
			FilesJson:      filesJSON,
			PatchText:      patchText,
			Truncated:      truncated,
			SecretRedacted: secretRedacted,
			TotalAdditions: int32(totalAdd),
			TotalDeletions: int32(totalDel),
			CreatedAt:      s.now(),
		})
		if err != nil {
			return fmt.Errorf("upsert run diff: %w", err)
		}
		return nil
	})
	if err != nil {
		return protocol.UploadRunDiffResponse{}, err
	}
	return protocol.UploadRunDiffResponse{
		RunID:          saved.RunID,
		FileCount:      len(files),
		TotalAdditions: int(saved.TotalAdditions),
		TotalDeletions: int(saved.TotalDeletions),
		Truncated:      saved.Truncated,
		SecretRedacted: saved.SecretRedacted,
	}, nil
}
