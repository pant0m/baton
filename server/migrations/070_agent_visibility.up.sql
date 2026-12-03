ALTER TABLE agents ADD COLUMN visibility text NOT NULL DEFAULT 'workspace',
    ADD CONSTRAINT agents_visibility_check
        CHECK (visibility IN ('workspace', 'private') AND (NOT is_chief_of_staff OR visibility = 'workspace'));
