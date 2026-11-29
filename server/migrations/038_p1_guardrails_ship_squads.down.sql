DELETE FROM squad_handoffs WHERE outcome IN (
    'parallel_fanout', 'parallel_synthesis',
    'maker_checker_review', 'maker_checker_return', 'maker_checker_pass'
);
ALTER TABLE squad_handoffs
    DROP CONSTRAINT squad_handoffs_outcome_check,
    ADD CONSTRAINT squad_handoffs_outcome_check CHECK (outcome IN (
        'direct', 'escalated_pair_limit', 'escalated_window_limit', 'escalated_no_next',
        'escalated_failure', 'leader_return', 'leader_intervention'
    ));

UPDATE squads SET mode = 'leader_dispatch' WHERE mode IN ('parallel_review', 'maker_checker');
ALTER TABLE squads
    DROP CONSTRAINT squads_mode_check,
    ADD CONSTRAINT squads_mode_check CHECK (mode IN ('leader_dispatch', 'direct_handoff'));

UPDATE runs SET trigger_kind = 'assign' WHERE trigger_kind IN (
    'squad_parallel', 'squad_synthesis', 'squad_review', 'ci_fix'
);
ALTER TABLE runs
    DROP CONSTRAINT runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'chat', 'retry', 'restart', 'followup', 'dependency'
    )),
    DROP COLUMN pr_url;

ALTER TABLE agents
    DROP COLUMN doom_loop_protection,
    DROP COLUMN max_run_cost_usd,
    DROP COLUMN max_run_tokens;
