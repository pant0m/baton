LOCK TABLE workspaces IN ACCESS EXCLUSIVE MODE;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM workspaces WHERE deleted_at IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot roll back workspace deletion while deleted workspaces are awaiting purge';
    END IF;
END $$;

DROP INDEX workspaces_deleted_at_idx;
DROP INDEX workspaces_slug_key;
ALTER TABLE workspaces
    ADD CONSTRAINT workspaces_slug_key UNIQUE (slug),
    DROP COLUMN updated_at,
    DROP COLUMN deleted_at;
