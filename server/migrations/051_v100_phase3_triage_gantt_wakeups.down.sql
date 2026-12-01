UPDATE runs SET trigger_kind = 'followup' WHERE trigger_kind = 'wakeup' AND issue_id IS NOT NULL;
UPDATE runs SET trigger_kind = 'chat' WHERE trigger_kind = 'wakeup' AND chat_id IS NOT NULL;

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed', 'failover'
    ));

DROP INDEX IF EXISTS wakeups_workspace_chat_idx;
DROP INDEX IF EXISTS wakeups_workspace_issue_idx;
DROP INDEX IF EXISTS wakeups_pending_fire_at_idx;
DROP TABLE IF EXISTS wakeups;

DROP INDEX IF EXISTS issue_reads_workspace_user_idx;
DROP TABLE IF EXISTS issue_reads;

DROP INDEX IF EXISTS issue_subscribers_workspace_user_idx;
DROP TABLE IF EXISTS issue_subscribers;

DROP INDEX IF EXISTS comment_reactions_workspace_comment_idx;
DROP INDEX IF EXISTS comment_reactions_workspace_issue_idx;
DROP TABLE IF EXISTS comment_reactions;

ALTER TABLE comments
    DROP COLUMN IF EXISTS resolved_by,
    DROP COLUMN IF EXISTS resolved_at;

UPDATE issue_views SET layout = 'board' WHERE layout = 'gantt';
ALTER TABLE issue_views DROP CONSTRAINT IF EXISTS issue_views_layout_check;
ALTER TABLE issue_views ADD CONSTRAINT issue_views_layout_check CHECK (layout IN ('board', 'swimlane', 'list'));

DROP INDEX IF EXISTS issues_workspace_duplicate_of_idx;
ALTER TABLE issues
    DROP CONSTRAINT IF EXISTS issues_dates_order_check,
    DROP COLUMN IF EXISTS duplicate_of_id;
