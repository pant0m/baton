ALTER TABLE runs
    DROP COLUMN leftover_ref,
    DROP COLUMN branch_name;

ALTER TABLE runtimes
    DROP COLUMN capabilities;
