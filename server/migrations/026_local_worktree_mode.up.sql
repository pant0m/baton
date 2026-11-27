ALTER TABLE runtimes
    ADD COLUMN capabilities jsonb NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE runs
    ADD COLUMN branch_name text NOT NULL DEFAULT '',
    ADD COLUMN leftover_ref text NOT NULL DEFAULT '';
