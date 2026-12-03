ALTER TABLE chat_messages DROP COLUMN wakeup_id;
DROP INDEX wakeups_pending_creator_idx;
ALTER TABLE wakeups
    DROP CONSTRAINT wakeups_condition_kind_check,
    DROP CONSTRAINT wakeups_condition_target_check,
    DROP COLUMN kind,
    DROP COLUMN condition_type,
    DROP COLUMN watched_issue_id,
    DROP COLUMN watched_issue_identifier,
    DROP COLUMN watched_issue_title,
    DROP COLUMN watched_statuses,
    DROP COLUMN watched_pr_states,
    DROP COLUMN watched_run_id,
    DROP COLUMN watched_member_id,
    DROP COLUMN created_run_id,
    DROP COLUMN creator_user_id,
    DROP COLUMN fired_reason,
    DROP COLUMN observed;
