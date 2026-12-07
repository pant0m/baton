SET LOCAL lock_timeout = '10s';

ALTER TABLE runs
    ADD COLUMN origin_user_id uuid;

UPDATE runs
SET origin_user_id = triggered_by_id
WHERE triggered_by_type = 'member'
  AND triggered_by_id <> '00000000-0000-0000-0000-000000000000'::uuid;

-- A run that another run led to inherits that run's origin. Each pass resolves one more link of a chain.
DO $$
DECLARE
    changed integer;
BEGIN
    FOR hop IN 1..32 LOOP
        UPDATE runs r
        SET origin_user_id = linked.origin_user_id
        FROM (
            SELECT c.workspace_id, c.id,
                COALESCE(p.origin_user_id, rt.origin_user_id, rf.origin_user_id) AS origin_user_id
            FROM runs c
            LEFT JOIN runs p ON p.workspace_id = c.workspace_id AND p.id = c.parent_run_id
            LEFT JOIN runs rt ON rt.workspace_id = c.workspace_id AND rt.id = c.retry_of_run_id
            LEFT JOIN runs rf ON rf.workspace_id = c.workspace_id AND rf.id = c.routed_from_run_id
            WHERE c.origin_user_id IS NULL
              AND COALESCE(p.origin_user_id, rt.origin_user_id, rf.origin_user_id) IS NOT NULL
        ) linked
        WHERE r.workspace_id = linked.workspace_id AND r.id = linked.id;

        GET DIAGNOSTICS changed = ROW_COUNT;
        EXIT WHEN changed = 0;
    END LOOP;
END $$;
