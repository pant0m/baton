ALTER TABLE run_diffs ADD COLUMN cumulative boolean NOT NULL DEFAULT false,
    ADD COLUMN machine_id text NOT NULL DEFAULT '',
    ADD COLUMN directory text NOT NULL DEFAULT '',
    ADD COLUMN target_branch text NOT NULL DEFAULT '',
    DROP CONSTRAINT run_diffs_pkey, ADD PRIMARY KEY (run_id, cumulative);
