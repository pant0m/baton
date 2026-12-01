ALTER TABLE plugins
    DROP COLUMN IF EXISTS source_commit_sha,
    DROP COLUMN IF EXISTS source_subpath,
    DROP COLUMN IF EXISTS source_ref,
    DROP COLUMN IF EXISTS source_url;

DROP INDEX IF EXISTS review_line_comments_issue_idx;
DROP INDEX IF EXISTS review_line_comments_review_idx;
DROP TABLE IF EXISTS review_line_comments;

DROP INDEX IF EXISTS run_diffs_issue_idx;
DROP TABLE IF EXISTS run_diffs;

DROP INDEX IF EXISTS runs_routed_from_idx;
ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed'
    )),
    DROP COLUMN IF EXISTS effective_thinking_level,
    DROP COLUMN IF EXISTS effective_model,
    DROP COLUMN IF EXISTS route_reason,
    DROP COLUMN IF EXISTS routed_from_run_id,
    DROP COLUMN IF EXISTS route_index;

ALTER TABLE agents
    DROP COLUMN IF EXISTS fallback_routes;
