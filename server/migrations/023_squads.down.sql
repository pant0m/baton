DROP INDEX comments_client_op_unique;
ALTER TABLE comments DROP COLUMN client_op_id;
DROP INDEX issues_workspace_assignee_idx;
DROP TABLE squad_handoffs;
DROP TABLE squad_members;
DROP TABLE squads;
