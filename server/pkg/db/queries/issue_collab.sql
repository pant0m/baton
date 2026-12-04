-- name: InitIssueCollab :exec
INSERT INTO issue_collab_states (workspace_id, issue_id)
VALUES (@workspace_id, @issue_id) ON CONFLICT (workspace_id, issue_id) DO UPDATE
SET epoch = gen_random_uuid(), revision = 0
WHERE issue_collab_states.state IS NULL AND issue_collab_states.revision > 0;

-- name: GetIssueCollab :one
SELECT * FROM issue_collab_states WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: SaveIssueCollab :execrows
UPDATE issue_collab_states SET state = @state, revision = @revision
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND epoch = @epoch
  AND (state IS NOT NULL OR issue_collab_states.revision = 0);

-- name: DeleteIssueCollab :exec
DELETE FROM issue_collab_states WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: IssueCollabEpoch :one
SELECT COALESCE((SELECT CASE WHEN s.state IS NULL AND s.revision > 0 THEN NULL ELSE s.epoch END
                 FROM issue_collab_states s WHERE s.workspace_id = @workspace_id AND s.issue_id = @issue_id),
                '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS epoch;

-- Continuous live saves extend the latest description activity of the same
-- writer instead of adding one per save.
-- name: ExtendDescriptionActivity :execrows
UPDATE issue_activities AS t SET created_at = @created_at
WHERE t.id = (
    SELECT a.id FROM issue_activities a
    WHERE a.workspace_id = @workspace_id AND a.issue_id = @issue_id
    ORDER BY a.created_at DESC, a.id DESC LIMIT 1
) AND t.workspace_id = @workspace_id AND t.action = 'description_changed'
  AND t.actor_type = @actor_type AND t.actor_id = @actor_id AND t.created_at >= @since;
