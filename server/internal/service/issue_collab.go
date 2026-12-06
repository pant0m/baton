package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// A pause longer than this between live saves of one writer starts a new
// description activity.
const liveDescriptionBurst = 10 * time.Minute

// ErrLiveIssueConflict tells the sidecar to reconcile before saving again.
type ErrLiveIssueConflict struct{ Code string }

func (e ErrLiveIssueConflict) Error() string { return "issue description changed: " + e.Code }

func lockLiveIssueWorkspace(ctx context.Context, q *db.Queries, ws uuid.UUID) error {
	if _, err := q.LockActiveWorkspaceForShare(ctx, ws); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIssueNotFound
		}
		return fmt.Errorf("lock live issue workspace: %w", err)
	}
	return nil
}

// CollabHead resolves ref and reports the live session the description is in.
// Issues are never archived; Archived stays false.
func (s *IssueService) CollabHead(ctx context.Context, wsID uuid.UUID, ref string) (uuid.UUID, CollabHead, error) {
	var id uuid.UUID
	var head CollabHead
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		if workspace.DeletedAt.Valid {
			return ErrIssueNotFound
		}
		row, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		epoch, err := q.IssueCollabEpoch(ctx, db.IssueCollabEpochParams{WorkspaceID: wsID, IssueID: row.ID})
		if err != nil {
			return fmt.Errorf("read issue collaboration epoch: %w", err)
		}
		id = row.ID
		head = CollabHead{Epoch: epoch, Revision: row.DescriptionRevision, ContentBytes: int32(len(row.Description))}
		return nil
	})
	return id, head, err
}

// CollabSnapshot opens the description's live state, starting a new epoch
// when the stored state was discarded.
func (s *IssueService) CollabSnapshot(ctx context.Context, wsID, id uuid.UUID) (CollabSnapshot, error) {
	var snapshot CollabSnapshot
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockLiveIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		row, err := visibleIssue(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if err := q.InitIssueCollab(ctx, db.InitIssueCollabParams{WorkspaceID: wsID, IssueID: id}); err != nil {
			return fmt.Errorf("init issue collaboration: %w", err)
		}
		state, err := q.GetIssueCollab(ctx, db.GetIssueCollabParams{WorkspaceID: wsID, IssueID: id})
		if err != nil {
			return fmt.Errorf("read issue collaboration: %w", err)
		}
		snapshot = CollabSnapshot{Content: NeutralDocMentions(row.Description), Revision: row.DescriptionRevision, Epoch: state.Epoch, StateRevision: state.Revision, State: state.State}
		return nil
	})
	return snapshot, err
}

// SaveLiveDescription stores what the live session accepted. Edits accepted
// before a writer lost access are still saved, as for docs; the relay
// already stopped relaying the session to that writer.
// Without contributors the save only stores the state, attributed to the
// member whose ticket the sidecar presents.
func (s *IssueService) SaveLiveDescription(ctx context.Context, wsID, id uuid.UUID, actor Actor, in LiveSave) (Issue, error) {
	if len(in.State) > 8<<20 {
		return Issue{}, ErrValidation{Field: "state", Message: "snapshot exceeds 8 MiB"}
	}
	if len(in.State) == 0 || in.Epoch == uuid.Nil {
		return Issue{}, ErrValidation{Field: "state", Message: "missing snapshot"}
	}
	for _, writer := range in.Contributors {
		if writer.Type != ActorMember || writer.ID == uuid.Nil {
			return Issue{}, ErrValidation{Field: "contributors", Message: "invalid contributor"}
		}
	}
	if len(in.Contributors) > 0 {
		actor = in.Contributors[len(in.Contributors)-1]
	}
	content := in.Content
	validated := IssueInput{Description: &content}
	if err := validateIssueInput(&validated); err != nil {
		return Issue{}, err
	}
	var issue Issue
	var changed, attachmentsChanged bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockLiveIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return issueLookupError("load live issue", err)
		}
		row, err = lockIssueForUpdate(ctx, q, row, nil)
		if err != nil {
			return err
		}
		if row.DescriptionRevision != in.Revision {
			return ErrLiveIssueConflict{Code: "revision_conflict"}
		}
		updated := row
		if *validated.Description != row.Description {
			updatedAt := s.now()
			attachmentsChanged, err = bindLiveDescriptionAttachments(ctx, q, wsID, id, append(in.Contributors, actor), row.Description, *validated.Description, updatedAt)
			if err != nil {
				return err
			}
			updated, err = q.UpdateIssue(ctx, db.UpdateIssueParams{
				WorkspaceID: wsID, ID: row.ID, Title: row.Title, Description: *validated.Description,
				AcceptanceCriteria: row.AcceptanceCriteria,
				IssueTypeKey:       row.IssueTypeKey, CustomFields: row.CustomFields, OwnerID: row.OwnerID,
				StatusKey: row.StatusKey, Priority: row.Priority, AssigneeType: row.AssigneeType, AssigneeID: row.AssigneeID,
				ProjectID: row.ProjectID, ParentID: row.ParentID, StartDate: row.StartDate, DueDate: row.DueDate,
				Position: row.Position, SelfCompleted: row.SelfCompleted, UpdatedAt: updatedAt, AttachmentsChanged: attachmentsChanged,
			})
			if err != nil {
				return fmt.Errorf("save live issue description: %w", err)
			}
			if err := autoSubscribeIssueUpdate(ctx, q, row, updated, updatedAt); err != nil {
				return err
			}
			extended, err := q.ExtendDescriptionActivity(ctx, db.ExtendDescriptionActivityParams{
				WorkspaceID: wsID, IssueID: id, CreatedAt: updated.UpdatedAt,
				ActorType: actor.Type, ActorID: actor.ID, Since: updatedAt.Add(-liveDescriptionBurst),
			})
			if err != nil {
				return fmt.Errorf("extend description activity: %w", err)
			}
			if extended == 0 {
				if err := RecordIssueActivities(ctx, q, actor, &row, updated, IssueActivityContext{AttachmentsChanged: attachmentsChanged}); err != nil {
					return err
				}
			}
			changed = true
		}
		count, err := q.SaveIssueCollab(ctx, db.SaveIssueCollabParams{WorkspaceID: wsID, IssueID: id, Revision: updated.DescriptionRevision, Epoch: in.Epoch, State: in.State})
		if err != nil {
			return fmt.Errorf("save issue collaboration state: %w", err)
		}
		if count == 0 {
			return ErrLiveIssueConflict{Code: "stale_epoch"}
		}
		issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
		return err
	})
	if err == nil && changed {
		s.publish(wsID, actor, EventIssueUpdated, issue)
		s.publish(wsID, actor, EventActivityCreated, issue.ID)
		if attachmentsChanged {
			s.publish(wsID, actor, EventIssueAttachmentsChanged, issue.ID)
		}
	}
	return issue, err
}

// bindLiveDescriptionAttachments binds files newly linked from the live
// description when one of the session's writers uploaded them. Removing a
// link keeps the file: an undo can bring the link back.
func bindLiveDescriptionAttachments(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, writers []Actor, previous, content string, now time.Time) (bool, error) {
	if !strings.Contains(content, "/api/attachments/") {
		return false, nil
	}
	known := map[uuid.UUID]bool{}
	for _, m := range docAttachmentRefPattern.FindAllStringSubmatch(previous, -1) {
		if id, err := uuid.Parse(m[1]); err == nil {
			known[id] = true
		}
	}
	var ids []uuid.UUID
	for _, m := range docAttachmentRefPattern.FindAllStringSubmatch(content, -1) {
		if id, err := uuid.Parse(m[1]); err == nil && !known[id] {
			known[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	rows, err := lockAttachments(ctx, q, wsID, ids, pgtype.UUID{})
	if err != nil {
		return false, err
	}
	var bind []uuid.UUID
	for _, row := range rows {
		if row.IssueID.Valid || row.ChatID.Valid || row.Size == 0 {
			continue
		}
		for _, writer := range writers {
			if row.UploaderType == writer.Type && row.UploaderID == writer.ID {
				bind = append(bind, row.ID)
				break
			}
		}
	}
	if len(bind) == 0 {
		return false, nil
	}
	if err := q.BindAttachments(ctx, db.BindAttachmentsParams{
		WorkspaceID: wsID, IssueID: pgconv.UUID(issueID), Ids: bind, BoundAt: pgconv.Timestamptz(now),
	}); err != nil {
		return false, fmt.Errorf("bind live description attachments: %w", err)
	}
	return true, nil
}
