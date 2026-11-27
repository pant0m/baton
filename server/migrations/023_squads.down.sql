DO $$
BEGIN
    LOCK TABLE workflow_steps, issues, comments, squads, squad_members, squad_handoffs IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM squads)
        OR EXISTS (SELECT 1 FROM squad_members)
        OR EXISTS (SELECT 1 FROM squad_handoffs)
        OR EXISTS (SELECT 1 FROM issues WHERE assignee_type = 'squad')
        OR EXISTS (SELECT 1 FROM workflow_steps WHERE handler_type = 'squad')
        OR EXISTS (SELECT 1 FROM comments WHERE author_squad_id IS NOT NULL OR author_is_guest)
        OR EXISTS (SELECT 1 FROM comments WHERE client_op_id IS NOT NULL)
    THEN
        RAISE EXCEPTION 'cannot revert migration 023 while squad data or comment operation IDs exist';
    END IF;
END $$;

DROP INDEX comments_client_op_unique;
ALTER TABLE comments DROP COLUMN client_op_id, DROP COLUMN author_squad_id, DROP COLUMN author_is_guest;
DROP INDEX issues_workspace_assignee_idx;
DROP TABLE squad_handoffs;
DROP TABLE squad_members;
DROP TABLE squads;
