package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func chatMessageAttachments(ctx context.Context, q *db.Queries, ws, chatID uuid.UUID, messageIDs []uuid.UUID) ([]db.Attachment, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	rows, err := q.ListChatMessageAttachments(ctx, db.ListChatMessageAttachmentsParams{
		WorkspaceID: ws, ChatID: pgconv.UUID(chatID), MessageIds: messageIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("list chat message attachments: %w", err)
	}
	return rows, nil
}

func chatDraftAttachments(ctx context.Context, q *db.Queries, ws, chatID, userID uuid.UUID) ([]db.Attachment, error) {
	rows, err := q.ListChatDraftAttachments(ctx, db.ListChatDraftAttachmentsParams{
		WorkspaceID: ws, ChatID: pgconv.UUID(chatID), UploaderID: userID,
	})
	if err != nil {
		return nil, fmt.Errorf("list recovered chat attachments: %w", err)
	}
	return rows, nil
}

func chatAttachmentsByMessage(rows []db.Attachment) map[uuid.UUID][]db.Attachment {
	out := make(map[uuid.UUID][]db.Attachment)
	for _, row := range rows {
		id := uuid.UUID(row.ChatMessageID.Bytes)
		out[id] = append(out[id], row)
	}
	return out
}

func attachmentIDs(rows []db.Attachment) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func lockChatUploads(ctx context.Context, q *db.Queries, chat db.Chat, userID uuid.UUID, ids []uuid.UUID) ([]db.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > commentAttachmentLimit {
		return nil, AttachmentIDError("attachment_ids", ids[commentAttachmentLimit], fmt.Sprintf("at most %d attachments are allowed", commentAttachmentLimit))
	}
	rows, err := lockAttachments(ctx, q, chat.WorkspaceID, ids, pgtype.UUID{})
	if err != nil {
		return nil, err
	}
	if len(rows) != len(ids) {
		lockedSet := make(map[uuid.UUID]struct{}, len(rows))
		for _, r := range rows {
			lockedSet[r.ID] = struct{}{}
		}
		for _, id := range ids {
			if _, ok := lockedSet[id]; !ok {
				return nil, AttachmentIDError("attachment_ids", id, "attachment was not found in this workspace; upload the file first")
			}
		}
		return nil, AttachmentIDsError("attachment_ids")
	}
	for _, row := range rows {
		if row.UploaderType != ActorMember || row.UploaderID != userID || row.Size == 0 ||
			row.IssueID.Valid || row.ChatMessageID.Valid || row.ChatID.Valid && row.ChatID.Bytes != chat.ID {
			return nil, AttachmentIDError("attachment_ids", row.ID, "attachment is already bound or was uploaded by another actor")
		}
		saved, err := q.AttachmentHasSavedReference(ctx, db.AttachmentHasSavedReferenceParams{
			WorkspaceID: chat.WorkspaceID, AttachmentID: row.ID,
		})
		if err != nil {
			return nil, fmt.Errorf("check chat upload references: %w", err)
		}
		if saved {
			return nil, AttachmentIDError("attachment_ids", row.ID, "attachment is already referenced by a saved document or issue")
		}
	}
	return rows, nil
}

func sameChatAttachments(rows []db.Attachment, ids []uuid.UUID) bool {
	current := attachmentIDs(rows)
	slices.SortFunc(current, compareUUID)
	requested := slices.Clone(ids)
	slices.SortFunc(requested, compareUUID)
	return slices.Equal(current, requested)
}

func detachChatAttachments(ctx context.Context, q *db.Queries, ws uuid.UUID, ids []uuid.UUID, recover bool, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	if err := q.DetachChatAttachments(ctx, db.DetachChatAttachmentsParams{WorkspaceID: ws, Ids: ids, Recover: recover}); err != nil {
		return fmt.Errorf("detach chat attachments: %w", err)
	}
	if recover {
		return nil
	}
	if err := q.DeleteAttachmentsAndQueueFiles(ctx, db.DeleteAttachmentsAndQueueFilesParams{
		WorkspaceID: ws, Ids: ids, CreatedAt: now,
	}); err != nil {
		return fmt.Errorf("queue chat attachment files: %w", err)
	}
	return nil
}

func readableChatAttachment(ctx context.Context, q *db.Queries, userID, id uuid.UUID) (db.Attachment, error) {
	params := db.GetChatDownloadableAttachmentParams{UserID: userID, ID: id}
	if run, ok := RunPrincipalFrom(ctx); ok {
		params.RunWorkspaceID = pgconv.UUID(run.WorkspaceID)
		params.RunChatID = pgconv.UUID(run.ChatID)
	}
	return q.GetChatDownloadableAttachment(ctx, params)
}

// lockNewIssueAttachments locks, in one ID-ordered statement, the chat
// attachments a new issue copies and the uploads its description binds once
// the issue exists, and returns the chat attachment IDs. The rows stay locked
// until the issue gets its own attachments.
func lockNewIssueAttachments(ctx context.Context, q *db.Queries, ws uuid.UUID, actor Actor, in IssueInput) ([]uuid.UUID, error) {
	chatIDs := in.ChatAttachmentIDs
	if source := in.ChatSource; source != nil {
		rows, err := chatMessageAttachments(ctx, q, ws, source.ChatID, []uuid.UUID{source.MessageID})
		if err != nil {
			return nil, err
		}
		chatIDs = attachmentIDs(rows)
	}
	if len(chatIDs) > descriptionAttachmentLimit {
		return nil, AttachmentIDError("attachment_ids", chatIDs[descriptionAttachmentLimit], fmt.Sprintf("at most %d attachments are allowed", descriptionAttachmentLimit))
	}
	if len(chatIDs)+len(in.DescriptionAttachmentIDs) > descriptionAttachmentLimit {
		return nil, AttachmentIDError("description_attachment_ids", in.DescriptionAttachmentIDs[descriptionAttachmentLimit-len(chatIDs)], fmt.Sprintf("at most %d attachments are allowed", descriptionAttachmentLimit))
	}
	ids := append(slices.Clone(chatIDs), in.DescriptionAttachmentIDs...)
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := lockAttachments(ctx, q, ws, ids, pgtype.UUID{})
	if err != nil {
		return nil, err
	}
	locked := make(map[uuid.UUID]db.Attachment, len(rows))
	for _, row := range rows {
		locked[row.ID] = row
	}
	for i, id := range ids {
		row, found := locked[id]
		// Removing the row rejects a repeated ID.
		delete(locked, id)
		if i >= len(chatIDs) {
			if !found || row.IssueID.Valid || row.ChatID.Valid || row.Size == 0 || row.UploaderType != actor.Type || row.UploaderID != actor.ID {
				return nil, AttachmentIDError("description_attachment_ids", id, "attachment was not found, is already bound, or was uploaded by another actor; upload a new file with \"baton attachment upload <file>\"")
			}
			continue
		}
		if !found || !row.ChatMessageID.Valid {
			return nil, AttachmentIDError("attachment_ids", id, "attachment is not a saved chat message attachment in this workspace")
		}
		if _, err := readableChatAttachment(ctx, q, actor.ID, row.ID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, AttachmentIDError("attachment_ids", id, "chat attachment is not accessible to this caller")
			}
			return nil, fmt.Errorf("authorize chat attachment for issue: %w", err)
		}
	}
	return chatIDs, nil
}

func attachmentSnapshots(rows []db.Attachment) []protocol.AttachmentSnapshot {
	if len(rows) == 0 {
		return nil
	}
	out := make([]protocol.AttachmentSnapshot, 0, len(rows))
	for _, row := range rows {
		out = append(out, protocol.AttachmentSnapshot{
			ID: row.ID, Filename: row.Filename, ContentType: row.ContentType, Size: row.Size,
		})
	}
	return out
}

func chatTurnAttachments(ctx context.Context, q *db.Queries, ws, chatID uuid.UUID, messages []db.ChatMessage) (map[uuid.UUID][]db.Attachment, error) {
	ids := make([]uuid.UUID, 0, len(messages))
	for _, msg := range messages {
		ids = append(ids, msg.ID)
	}
	rows, err := chatMessageAttachments(ctx, q, ws, chatID, ids)
	return chatAttachmentsByMessage(rows), err
}
