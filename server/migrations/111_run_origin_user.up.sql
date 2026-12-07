SET LOCAL lock_timeout = '10s';

ALTER TABLE runs
    ADD COLUMN origin_user_id uuid;

DO $$
DECLARE
    batch_rows integer;
    hop_rows integer;
    hop integer;
BEGIN
    LOOP
        WITH batch AS (
            SELECT r.workspace_id, r.id
            FROM runs r
            WHERE r.origin_user_id IS NULL
              AND r.triggered_by_type = 'member'
              AND r.triggered_by_id <> '00000000-0000-0000-0000-000000000000'::uuid
            ORDER BY r.id
            LIMIT 5000
            FOR UPDATE
        )
        UPDATE runs r
        SET origin_user_id = r.triggered_by_id
        FROM batch b
        WHERE r.workspace_id = b.workspace_id AND r.id = b.id;

        GET DIAGNOSTICS batch_rows = ROW_COUNT;
        EXIT WHEN batch_rows = 0;
    END LOOP;

    FOR hop IN 1..32 LOOP
        hop_rows := 0;
        LOOP
            WITH batch AS (
                SELECT r.workspace_id, r.id,
                    COALESCE(p.origin_user_id, rt.origin_user_id, rf.origin_user_id) AS resolved_origin
                FROM runs r
                LEFT JOIN runs p ON p.workspace_id = r.workspace_id AND p.id = r.parent_run_id
                LEFT JOIN runs rt ON rt.workspace_id = r.workspace_id AND rt.id = r.retry_of_run_id
                LEFT JOIN runs rf ON rf.workspace_id = r.workspace_id AND rf.id = r.routed_from_run_id
                WHERE r.origin_user_id IS NULL
                  AND COALESCE(p.origin_user_id, rt.origin_user_id, rf.origin_user_id) IS NOT NULL
                ORDER BY r.id
                LIMIT 5000
                FOR UPDATE OF r
            )
            UPDATE runs r
            SET origin_user_id = b.resolved_origin
            FROM batch b
            WHERE r.workspace_id = b.workspace_id AND r.id = b.id;

            GET DIAGNOSTICS batch_rows = ROW_COUNT;
            hop_rows := hop_rows + batch_rows;
            EXIT WHEN batch_rows = 0;
        END LOOP;
        EXIT WHEN hop_rows = 0;
    END LOOP;
END $$;
