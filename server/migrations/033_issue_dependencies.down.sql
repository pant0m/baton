UPDATE runs SET trigger_kind = 'assign' WHERE trigger_kind = 'dependency';
ALTER TABLE runs DROP CONSTRAINT runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'chat', 'retry', 'restart', 'followup'
    ));

DROP INDEX issues_dependency_start_held_idx;
ALTER TABLE issues DROP COLUMN dependency_start_held;
DROP TABLE issue_dependencies;
