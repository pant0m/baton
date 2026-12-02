-- name: ListIssueDeliverables :many
SELECT d.* FROM issue_deliverables d
WHERE d.workspace_id = @workspace_id AND issue_id = @issue_id
AND (NOT @filter_viewer::boolean OR d.current_doc_id IS NULL OR EXISTS (
    SELECT 1 FROM doc_readers dr WHERE dr.workspace_id=d.workspace_id AND dr.doc_id=d.current_doc_id AND dr.user_id = @viewer_id::uuid))
ORDER BY created_at ASC, id ASC;

-- name: ListIssueDeliverableVersionsByIssue :many
SELECT d.* FROM issue_deliverable_versions d
WHERE d.workspace_id = @workspace_id AND issue_id = @issue_id
AND (NOT @filter_viewer::boolean OR d.doc_id IS NULL OR EXISTS (
    SELECT 1 FROM doc_readers dr WHERE dr.workspace_id=d.workspace_id AND dr.doc_id=d.doc_id AND dr.user_id = @viewer_id::uuid))
ORDER BY deliverable_id, version DESC;

-- name: ListIssueDeliverableVersions :many
SELECT d.* FROM issue_deliverable_versions d
WHERE d.workspace_id = @workspace_id AND deliverable_id = @deliverable_id
AND (NOT @filter_viewer::boolean OR d.doc_id IS NULL OR EXISTS (
    SELECT 1 FROM doc_readers dr WHERE dr.workspace_id=d.workspace_id AND dr.doc_id=d.doc_id AND dr.user_id = @viewer_id::uuid))
ORDER BY version DESC;

-- name: GetIssueDeliverable :one
SELECT * FROM issue_deliverables
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id;

-- name: GetIssueDeliverableByID :one
SELECT * FROM issue_deliverables
WHERE workspace_id = @workspace_id AND id = @id;

-- name: GetDownloadableIssueDeliverable :one
SELECT d.* FROM issue_deliverables d
JOIN members m ON m.workspace_id = d.workspace_id AND m.user_id = @user_id
WHERE d.id = @id;

-- name: GetIssueDeliverableBySlot :one
SELECT * FROM issue_deliverables
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND slot_key = @slot_key;

-- name: CreateIssueDeliverable :one
INSERT INTO issue_deliverables (
    workspace_id, issue_id, slot_key, title, kind, current_version,
    current_attachment_id, current_doc_id, current_doc_revision,
    current_url, current_filename, current_content_type, current_size,
    created_by_type, created_by_id, created_at, updated_at
) VALUES (
    @workspace_id, @issue_id, @slot_key, @title, @kind, 1,
    sqlc.narg(current_attachment_id), sqlc.narg(current_doc_id), sqlc.narg(current_doc_revision),
    @current_url, @current_filename, @current_content_type, @current_size,
    @created_by_type, @created_by_id, @now, @now
)
RETURNING *;

-- name: UpdateIssueDeliverableCurrent :one
UPDATE issue_deliverables
SET title = @title,
    kind = @kind,
    current_version = current_version + 1,
    current_attachment_id = sqlc.narg(current_attachment_id),
    current_doc_id = sqlc.narg(current_doc_id),
    current_doc_revision = sqlc.narg(current_doc_revision),
    current_url = @current_url,
    current_filename = @current_filename,
    current_content_type = @current_content_type,
    current_size = @current_size,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: CreateIssueDeliverableVersion :one
INSERT INTO issue_deliverable_versions (
    workspace_id, deliverable_id, issue_id, version,
    attachment_id, doc_id, doc_revision, external_url,
    filename, content_type, size, change_note,
    author_type, author_id, created_at
) VALUES (
    @workspace_id, @deliverable_id, @issue_id, @version,
    sqlc.narg(attachment_id), sqlc.narg(doc_id), sqlc.narg(doc_revision), @external_url,
    @filename, @content_type, @size, @change_note,
    @author_type, @author_id, @created_at
)
RETURNING *;

-- name: GetIssueDeliverableVersion :one
SELECT * FROM issue_deliverable_versions
WHERE workspace_id = @workspace_id AND deliverable_id = @deliverable_id AND version = @version;

-- name: DeleteIssueDeliverableVersions :exec
DELETE FROM issue_deliverable_versions
WHERE workspace_id = @workspace_id AND deliverable_id = @deliverable_id;

-- name: DeleteIssueDeliverable :exec
DELETE FROM issue_deliverables
WHERE workspace_id = @workspace_id AND id = @id;

-- name: DeleteIssueDeliverableVersionsByIssue :exec
DELETE FROM issue_deliverable_versions
WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: DeleteIssueDeliverablesByIssue :exec
DELETE FROM issue_deliverables
WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: LockIssueDeliverablesForIssue :many
SELECT * FROM issue_deliverables
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY created_at ASC, id ASC
FOR UPDATE;

-- name: AcceptIssueDeliverablesForIssue :exec
UPDATE issue_deliverables
SET accepted_version = current_version,
    accepted_review_id = sqlc.narg(accepted_review_id),
    accepted_at = sqlc.narg(accepted_at),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: IsAttachmentReferencedByDeliverable :one
SELECT EXISTS (
    SELECT 1 FROM issue_deliverable_versions v
    WHERE v.workspace_id = @workspace_id AND v.attachment_id = @attachment_id::uuid
);
