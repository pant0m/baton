DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM wakeups
        WHERE mode <> 'once' OR deadline_action <> 'wake' OR fired_reason = 'manual'
            OR condition_type IN ('issue_assignee', 'issue_label', 'periodic')
            OR (condition_type = 'run_finished' AND watched_run_id IS NULL)
            OR 'checks_finished' = ANY(watched_pr_states)
    ) THEN
        RAISE EXCEPTION 'cannot revert wakeup rules while new rule data exists';
    END IF;
END $$;

ALTER TABLE issue_activities DROP COLUMN source_wakeup_id;
DROP INDEX runs_issue_finished_idx;
DROP INDEX runs_queued_wakeup_idx;
ALTER TABLE runs DROP COLUMN wakeup_id;

ALTER TABLE wakeups
    DROP CONSTRAINT wakeups_status_check,
    DROP CONSTRAINT wakeups_condition_type_check,
    DROP CONSTRAINT wakeups_condition_target_check,
    DROP CONSTRAINT wakeups_fired_reason_check,
    DROP COLUMN mode,
    DROP COLUMN max_fires,
    DROP COLUMN fire_count,
    DROP COLUMN deadline_action,
    DROP COLUMN next_fire_at,
    DROP COLUMN interval_minutes,
    DROP COLUMN daily_time,
    DROP COLUMN time_zone,
    DROP COLUMN watched_assignee_type,
    DROP COLUMN watched_assignee_id,
    DROP COLUMN watched_label_id,
    DROP COLUMN watched_agent_id,
    DROP COLUMN watched_outcomes,
    DROP COLUMN event_at,
    DROP COLUMN event_id,
    DROP COLUMN matched_keys,
    ADD CONSTRAINT wakeups_status_check CHECK (status IN ('pending', 'fired', 'cancelled', 'failed')),
    ADD CONSTRAINT wakeups_condition_type_check CHECK (condition_type IN ('', 'issue_status', 'children_done', 'pull_request', 'run_finished', 'member_comment')),
    ADD CONSTRAINT wakeups_condition_target_check CHECK (
        (watched_run_id IS NOT NULL) = (condition_type = 'run_finished') AND
        (watched_issue_id IS NOT NULL) = (kind = 'condition' AND condition_type <> 'run_finished')
    ),
    ADD CONSTRAINT wakeups_fired_reason_check CHECK (fired_reason IN ('', 'time', 'condition_met', 'deadline'));
