package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const multipartAllowance = 64 << 10

type attachmentResponse struct {
	ID          uuid.UUID `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int64     `json:"size"`
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"created_at"`
}

func toAttachmentResponse(row db.Attachment) attachmentResponse {
	return attachmentResponse{
		ID: row.ID, Filename: row.Filename, ContentType: row.ContentType, Size: row.Size,
		URL: "/api/attachments/" + row.ID.String(), CreatedAt: row.CreatedAt,
	}
}

func toAttachmentResponses(rows []db.Attachment) []attachmentResponse {
	out := make([]attachmentResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toAttachmentResponse(row))
	}
	return out
}

func readAttachmentIDs(w http.ResponseWriter, field string, raw json.RawMessage) ([]uuid.UUID, bool) {
	var ids []uuid.UUID
	if err := json.Unmarshal(raw, &ids); err != nil || ids == nil {
		var rawStrings []string
		if json.Unmarshal(raw, &rawStrings) == nil && rawStrings != nil {
			for _, item := range rawStrings {
				if _, pErr := uuid.Parse(item); pErr != nil {
					writeValidationError(w, field, service.AttachmentRawIDError(field, item).Message)
					return nil, false
				}
			}
		}
		writeValidationError(w, field, service.AttachmentIDsError(field).Message)
		return nil, false
	}
	return ids, true
}

func (h *Handler) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "content type must be multipart/form-data")
		return
	}
	limit := int64(h.deps.Config.MaxUploadMB) << 20
	if r.ContentLength > limit+multipartAllowance {
		h.writeAttachmentError(w, "upload attachment", service.ErrFileTooLarge)
		return
	}
	body := &attachmentUploadBody{
		body:       http.MaxBytesReader(w, r.Body, limit+multipartAllowance),
		controller: http.NewResponseController(w),
		idle:       h.deps.UploadIdleTimeout,
		absolute:   time.Now().Add(h.deps.UploadMaxDuration),
	}
	reader := multipart.NewReader(body, params["boundary"])
	for {
		part, err := reader.NextRawPart()
		if err != nil {
			if err == io.EOF {
				if _, readErr := io.Copy(io.Discard, body); readErr != nil {
					err = readErr
				}
			}
			h.writeUploadError(w, "read attachment form", attachmentFormError(err), body)
			return
		}
		filename, isFile := attachmentPartFilename(part)
		if !isFile {
			continue
		}
		actor, err := service.ActorFromContext(r.Context())
		if err != nil {
			h.internalError(w, "upload attachment", err)
			return
		}
		ws, _, _ := middleware.WorkspaceFrom(r.Context())
		row, err := h.attachments.Upload(r.Context(), ws.ID, actor, filename, &attachmentFormFile{
			part: part, reader: reader, body: body,
		}, limit)
		if err != nil {
			h.writeUploadError(w, "upload attachment", err, body)
			return
		}
		writeJSON(w, http.StatusCreated, toAttachmentResponse(row))
		return
	}
}

type attachmentUploadBody struct {
	body         io.Reader
	controller   *http.ResponseController
	idle         time.Duration
	absolute     time.Time
	interruption error
}

func (b *attachmentUploadBody) renewDeadline() error {
	deadline := time.Now().Add(b.idle)
	if b.absolute.Before(deadline) {
		deadline = b.absolute
	}
	return b.controller.SetReadDeadline(deadline)
}

type attachmentReadDeadlineError struct{ error }

func (b *attachmentUploadBody) Read(p []byte) (int, error) {
	if !time.Now().Before(b.absolute) {
		b.interruption = context.DeadlineExceeded
		return 0, b.interruption
	}
	if err := b.renewDeadline(); err != nil {
		return 0, &attachmentReadDeadlineError{err}
	}
	n, err := b.body.Read(p)
	var tooLarge *http.MaxBytesError
	if err != nil && err != io.EOF && !errors.As(err, &tooLarge) {
		b.interruption = err
	}
	return n, err
}

func (h *Handler) writeUploadError(w http.ResponseWriter, action string, err error, body *attachmentUploadBody) {
	// The request context can reach storage before a buffered read error does.
	if body.interruption != nil {
		h.deps.Logger.Debug("attachment upload interrupted", "error", body.interruption)
		writeValidationError(w, "file", "upload was interrupted")
		return
	}
	var deadlineErr *attachmentReadDeadlineError
	if errors.As(err, &deadlineErr) {
		h.internalError(w, "set upload read deadline", err)
		return
	}
	h.writeAttachmentError(w, action, err)
}

func attachmentPartFilename(part *multipart.Part) (string, bool) {
	_, params, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	filename, ok := params["filename"]
	return filename, ok && part.FormName() == "file"
}

type attachmentFormFile struct {
	part     *multipart.Part
	reader   *multipart.Reader
	body     io.Reader
	terminal error
}

// Finish parsing the envelope before allowing the store to publish the file.
func (f *attachmentFormFile) Read(p []byte) (int, error) {
	if f.terminal != nil {
		return 0, f.terminal
	}
	n, err := f.part.Read(p)
	if err == io.EOF {
		f.terminal = f.finish()
	} else if err != nil {
		f.terminal = attachmentFormError(err)
	}
	if n > 0 {
		return n, nil
	}
	return 0, f.terminal
}

func (f *attachmentFormFile) finish() error {
	var duplicate bool
	for {
		part, err := f.reader.NextRawPart()
		if err == io.EOF {
			if _, err := io.Copy(io.Discard, f.body); err != nil {
				return attachmentFormError(err)
			}
			if duplicate {
				return service.ErrValidation{Field: "file", Message: "expected exactly one file part"}
			}
			return io.EOF
		}
		if err != nil {
			return attachmentFormError(err)
		}
		if _, isFile := attachmentPartFilename(part); isFile {
			duplicate = true
		}
	}
}

func attachmentFormError(err error) error {
	var deadlineErr *attachmentReadDeadlineError
	if errors.As(err, &deadlineErr) {
		return err
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return service.ErrFileTooLarge
	}
	return service.ErrValidation{Field: "file", Message: "expected a valid multipart form with a file part"}
}

func attachmentDownloadHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "private, no-cache")
		next.ServeHTTP(w, r)
	})
}

type attachmentContentWriter struct{ http.ResponseWriter }

func (w attachmentContentWriter) WriteHeader(status int) {
	// ServeContent removes Cache-Control when it writes a range error.
	w.Header().Set("Cache-Control", "private, no-cache")
	w.ResponseWriter.WriteHeader(status)
}

func (h *Handler) downloadAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAttachmentNotFound)
	if !ok {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	row, file, err := h.attachments.OpenDownload(r.Context(), user.ID, id)
	if err != nil {
		h.writeAttachmentError(w, "download attachment", err)
		return
	}
	defer file.Close()
	inline := false
	switch row.ContentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		inline = !slices.Contains(r.URL.Query()["download"], "1")
	}
	w.Header().Set("Content-Type", row.ContentType)
	w.Header().Set("Content-Disposition", attachmentDisposition(row.Filename, inline))
	http.ServeContent(attachmentContentWriter{w}, r, row.Filename, row.CreatedAt, file)
}

func attachmentPreviewHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "private, no-store")
		next.ServeHTTP(w, r)
	})
}

type attachmentPreviewResponse struct {
	attachmentResponse
	Kind      string `json:"kind"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
}

// previewAttachment returns the start of a text attachment as JSON string data,
// so markup in the file is never served as a document.
func (h *Handler) previewAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAttachmentNotFound)
	if !ok {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	preview, err := h.attachments.Preview(r.Context(), user.ID, id)
	if err != nil {
		h.writeAttachmentError(w, "preview attachment", err)
		return
	}
	writeJSON(w, http.StatusOK, attachmentPreviewResponse{
		attachmentResponse: toAttachmentResponse(preview.Attachment),
		Kind:               preview.Kind, Content: preview.Content, Truncated: preview.Truncated,
	})
}

func attachmentDisposition(filename string, inline bool) string {
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	fallback := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, filename)
	encoded := strings.ReplaceAll(url.QueryEscape(filename), "+", "%20")
	return disposition + "; filename=" + fallback + "; filename*=UTF-8''" + encoded
}

func (h *Handler) deleteAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAttachmentNotFound)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete attachment", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.attachments.Delete(r.Context(), ws.ID, id, actor, member.Role); err != nil {
		h.writeAttachmentError(w, "delete attachment", err)
		return
	}
	h.attachments.Kick()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listIssueAttachments(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.attachments.ListIssue(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "list issue attachments", err)
		return
	}
	type issueAttachment struct {
		attachmentResponse
		CommentID *uuid.UUID `json:"comment_id"`
	}
	out := make([]issueAttachment, 0, len(rows))
	for _, row := range rows {
		out = append(out, issueAttachment{toAttachmentResponse(row), pgconv.PtrUUID(row.CommentID)})
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Attachments []issueAttachment `json:"attachments"`
	}{Attachments: out})
}

func (h *Handler) writeAttachmentError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		serviceError{service.ErrFileTooLarge, http.StatusRequestEntityTooLarge, "file_too_large", service.ErrFileTooLarge.Error()},
		serviceError{service.ErrAttachmentNotFound, http.StatusNotFound, "not_found", "not found"},
		serviceError{service.ErrAttachmentForbidden, http.StatusForbidden, "forbidden", "forbidden"},
		forbiddenError(service.ErrRunForbidden),
		serviceError{service.ErrAttachmentNotPreviewable, http.StatusUnsupportedMediaType, "unsupported_media_type", service.ErrAttachmentNotPreviewable.Error()},
	)
}
