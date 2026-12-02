DELETE FROM run_diffs WHERE cumulative;
ALTER TABLE run_diffs DROP CONSTRAINT run_diffs_pkey, DROP COLUMN cumulative, DROP COLUMN machine_id,
    DROP COLUMN directory, DROP COLUMN target_branch, ADD PRIMARY KEY (run_id);
