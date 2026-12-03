ALTER TABLE wakeups
    DROP CONSTRAINT wakeups_status_check,
    DROP CONSTRAINT wakeups_condition_type_check,
    DROP CONSTRAINT wakeups_condition_target_check,
    DROP CONSTRAINT wakeups_fired_reason_check,
    ADD COLUMN mode text NOT NULL DEFAULT 'once' CHECK (mode IN ('once', 'repeat')),
    ADD COLUMN max_fires integer NOT NULL DEFAULT 1 CHECK (max_fires BETWEEN 1 AND 200),
    ADD COLUMN fire_count integer NOT NULL DEFAULT 0 CHECK (fire_count BETWEEN 0 AND max_fires),
    ADD COLUMN deadline_action text NOT NULL DEFAULT 'wake' CHECK (deadline_action IN ('wake', 'end')),
    ADD COLUMN next_fire_at timestamptz,
    ADD COLUMN interval_minutes integer NOT NULL DEFAULT 0,
    ADD COLUMN daily_time text NOT NULL DEFAULT '',
    ADD COLUMN time_zone text NOT NULL DEFAULT '',
    ADD COLUMN watched_assignee_type text NOT NULL DEFAULT '',
    ADD COLUMN watched_assignee_id uuid,
    ADD COLUMN watched_label_id uuid,
    ADD COLUMN watched_agent_id uuid,
    ADD COLUMN watched_outcomes text[] NOT NULL DEFAULT '{}',
    ADD COLUMN event_at timestamptz,
    ADD COLUMN event_id uuid,
    ADD COLUMN matched_keys text[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT wakeups_status_check CHECK (status IN ('pending', 'fired', 'cancelled', 'failed', 'expired')),
    ADD CONSTRAINT wakeups_condition_type_check CHECK (condition_type IN ('', 'issue_status', 'issue_assignee', 'issue_label', 'children_done', 'pull_request', 'run_finished', 'member_comment', 'periodic')),
    ADD CONSTRAINT wakeups_condition_target_check CHECK (
        (watched_run_id IS NOT NULL OR watched_issue_id IS NOT NULL) = (kind = 'condition' AND condition_type <> 'periodic')
        AND (watched_run_id IS NULL OR (watched_issue_id IS NULL AND condition_type = 'run_finished'))
    ),
    ADD CONSTRAINT wakeups_fired_reason_check CHECK (fired_reason IN ('', 'time', 'condition_met', 'deadline', 'periodic', 'manual'));

UPDATE wakeups SET fire_count = 1 WHERE status = 'fired';

ALTER TABLE runs ADD COLUMN wakeup_id uuid;
UPDATE runs r SET wakeup_id = w.id FROM wakeups w
WHERE r.workspace_id = w.workspace_id AND r.id = w.fired_run_id AND r.trigger_kind = 'wakeup';

CREATE INDEX runs_queued_wakeup_idx ON runs (workspace_id, wakeup_id, id)
WHERE wakeup_id IS NOT NULL AND status = 'queued';
CREATE INDEX runs_issue_finished_idx ON runs (workspace_id, issue_id, finished_at, id)
WHERE issue_id IS NOT NULL AND finished_at IS NOT NULL;

ALTER TABLE issue_activities ADD COLUMN source_wakeup_id uuid;
