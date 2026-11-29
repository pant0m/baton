ALTER TABLE agents
    ADD COLUMN max_run_tokens bigint CONSTRAINT agents_max_run_tokens_check CHECK (max_run_tokens IS NULL OR max_run_tokens > 0),
    ADD COLUMN max_run_cost_usd double precision CONSTRAINT agents_max_run_cost_usd_check CHECK (max_run_cost_usd IS NULL OR max_run_cost_usd > 0),
    ADD COLUMN doom_loop_protection boolean NOT NULL DEFAULT true;

ALTER TABLE runs
    ADD COLUMN pr_url text NOT NULL DEFAULT '',
    DROP CONSTRAINT runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency'
    ));

ALTER TABLE squads
    DROP CONSTRAINT squads_mode_check,
    ADD CONSTRAINT squads_mode_check CHECK (mode IN (
        'leader_dispatch', 'direct_handoff', 'parallel_review', 'maker_checker'
    ));

ALTER TABLE squad_handoffs
    DROP CONSTRAINT squad_handoffs_outcome_check,
    ADD CONSTRAINT squad_handoffs_outcome_check CHECK (outcome IN (
        'direct', 'escalated_pair_limit', 'escalated_window_limit', 'escalated_no_next',
        'escalated_failure', 'leader_return', 'leader_intervention',
        'parallel_fanout', 'parallel_synthesis',
        'maker_checker_review', 'maker_checker_return', 'maker_checker_pass'
    ));
