ALTER TABLE wakeups
    ADD COLUMN summary text NOT NULL DEFAULT '' CHECK (char_length(summary) <= 160),
    DROP CONSTRAINT wakeups_condition_type_check,
    ADD CONSTRAINT wakeups_condition_type_check CHECK (condition_type IN (
        '', 'issue_status', 'issue_assignee', 'issue_label', 'children_done', 'pull_request',
        'run_finished', 'member_comment', 'periodic', 'review_decided'
    ));

WITH ranked AS (
    SELECT workspace_id, id, row_number() OVER (
        PARTITION BY workspace_id, chat_id, condition_type, watched_issue_id, watched_run_id, watched_member_id,
            watched_assignee_type, watched_assignee_id, watched_label_id, watched_agent_id,
            interval_minutes, daily_time, time_zone,
            ARRAY(SELECT DISTINCT unnest(w.watched_statuses) ORDER BY 1),
            ARRAY(SELECT DISTINCT unnest(w.watched_pr_states) ORDER BY 1),
            ARRAY(SELECT DISTINCT unnest(w.watched_outcomes) ORDER BY 1)
        ORDER BY updated_at DESC, id DESC
    ) AS rank
    FROM wakeups w WHERE chat_id IS NOT NULL AND kind = 'condition' AND status = 'pending'
)
UPDATE wakeups w SET status = 'cancelled'
FROM ranked r WHERE w.workspace_id = r.workspace_id AND w.id = r.id AND r.rank > 1;
