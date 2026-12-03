ALTER TABLE wakeups
    ADD COLUMN kind text NOT NULL DEFAULT 'time' CHECK (kind IN ('time', 'condition')),
    ADD COLUMN condition_type text NOT NULL DEFAULT '' CHECK (condition_type IN ('', 'issue_status', 'children_done', 'pull_request', 'run_finished', 'member_comment')),
    ADD COLUMN watched_issue_id uuid,
    ADD COLUMN watched_issue_identifier text NOT NULL DEFAULT '',
    ADD COLUMN watched_issue_title text NOT NULL DEFAULT '',
    ADD COLUMN watched_statuses text[] NOT NULL DEFAULT '{}',
    ADD COLUMN watched_pr_states text[] NOT NULL DEFAULT '{}',
    ADD COLUMN watched_run_id uuid,
    ADD COLUMN watched_member_id uuid,
    ADD COLUMN created_run_id uuid,
    ADD COLUMN creator_user_id uuid,
    ADD COLUMN fired_reason text NOT NULL DEFAULT '' CHECK (fired_reason IN ('', 'time', 'condition_met', 'deadline')),
    ADD COLUMN observed text NOT NULL DEFAULT '',
    ADD CONSTRAINT wakeups_condition_kind_check CHECK ((kind = 'condition') = (condition_type <> '')),
    ADD CONSTRAINT wakeups_condition_target_check CHECK (
        (watched_run_id IS NOT NULL) = (condition_type = 'run_finished') AND
        (watched_issue_id IS NOT NULL) = (kind = 'condition' AND condition_type <> 'run_finished')
    );

UPDATE wakeups SET fired_reason = 'time', observed = 'Scheduled time reached.' WHERE status = 'fired';

CREATE INDEX wakeups_pending_creator_idx ON wakeups (workspace_id, created_by_type, created_by_id) WHERE status = 'pending';

ALTER TABLE chat_messages ADD COLUMN wakeup_id uuid;
