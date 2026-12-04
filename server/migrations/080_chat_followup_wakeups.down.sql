DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM wakeups WHERE condition_type = 'review_decided') THEN
        RAISE EXCEPTION 'cannot downgrade wakeups while review decision rules exist';
    END IF;
END $$;

ALTER TABLE wakeups
    DROP COLUMN summary,
    DROP CONSTRAINT wakeups_condition_type_check,
    ADD CONSTRAINT wakeups_condition_type_check CHECK (condition_type IN (
        '', 'issue_status', 'issue_assignee', 'issue_label', 'children_done', 'pull_request',
        'run_finished', 'member_comment', 'periodic'
    ));
