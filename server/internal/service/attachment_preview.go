package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

// AttachmentPreviewLimit is the most file content one preview returns.
const AttachmentPreviewLimit = 64 << 10

// Attachment preview kinds. Delimited tables are CSV; everything else is text.
const (
	AttachmentPreviewText = "text"
	AttachmentPreviewCSV  = "csv"
)

var ErrAttachmentNotPreviewable = errors.New("this file cannot be previewed as text")

// The client offers previews for the same names (textPreviewExtensions in
// packages/core/attachments/preview.ts); a test there compares the two lists.
var previewTextExtensions = map[string]bool{
	"txt": true, "md": true, "markdown": true, "log": true, "json": true, "jsonl": true,
	"yaml": true, "yml": true, "toml": true, "ini": true, "conf": true, "sql": true,
	"diff": true, "patch": true, "sh": true, "py": true, "go": true, "rs": true,
	"java": true, "rb": true, "c": true, "h": true, "cpp": true, "ts": true, "tsx": true,
	"js": true, "jsx": true, "mjs": true, "cjs": true, "css": true, "html": true, "htm": true,
	"xml": true, "svg": true,
}

var previewTextNames = map[string]bool{"dockerfile": true, "makefile": true}

// attachmentPreviewKind classifies a stored file name. Uploads drop leading
// dots, so ".env.example" is stored as "env.example".
func attachmentPreviewKind(filename string) string {
	name := strings.ToLower(filename)
	ext := strings.TrimPrefix(path.Ext(name), ".")
	switch {
	case ext == "csv" || ext == "tsv":
		return AttachmentPreviewCSV
	case previewTextExtensions[ext] || previewTextNames[name] || strings.HasSuffix(name, "env.example"):
		return AttachmentPreviewText
	}
	return ""
}

type AttachmentPreview struct {
	Attachment db.Attachment
	Kind       string
	Content    string
	// Truncated reports that Content holds only the first AttachmentPreviewLimit bytes.
	Truncated bool
}

// Preview returns the start of a text attachment under the download rules of
// OpenDownload. A name outside the text formats, or content that is not UTF-8
// text, is not previewable.
func (s *AttachmentService) Preview(ctx context.Context, userID, id uuid.UUID) (AttachmentPreview, error) {
	row, err := s.downloadable(ctx, userID, id)
	if err != nil {
		return AttachmentPreview{}, err
	}
	kind := attachmentPreviewKind(row.Filename)
	if kind == "" {
		return AttachmentPreview{}, ErrAttachmentNotPreviewable
	}
	file, err := s.openFile(ctx, row)
	if err != nil {
		return AttachmentPreview{}, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, AttachmentPreviewLimit))
	if err != nil {
		return AttachmentPreview{}, fmt.Errorf("read attachment preview: %w", err)
	}
	truncated := row.Size > AttachmentPreviewLimit
	if truncated {
		content = trimPartialRune(content)
	}
	if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
		return AttachmentPreview{}, ErrAttachmentNotPreviewable
	}
	return AttachmentPreview{Attachment: row, Kind: kind, Content: string(content), Truncated: truncated}, nil
}

// trimPartialRune drops a UTF-8 sequence that the read limit cut short.
func trimPartialRune(content []byte) []byte {
	for i := len(content) - 1; i >= 0 && i >= len(content)-utf8.UTFMax; i-- {
		if utf8.RuneStart(content[i]) {
			if !utf8.FullRune(content[i:]) {
				return content[:i]
			}
			break
		}
	}
	return content
}
