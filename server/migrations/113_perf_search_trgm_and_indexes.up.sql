-- Performance indexes: pg_trgm GIN indexes for hybrid FTS + ILIKE search,
-- composite indexes for runs/run_usage analytics, and partial GIN for issue properties.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX IF NOT EXISTS issues_title_trgm_idx
    ON issues USING GIN (title gin_trgm_ops);

CREATE INDEX IF NOT EXISTS issues_description_trgm_idx
    ON issues USING GIN (description gin_trgm_ops);

CREATE INDEX IF NOT EXISTS comments_body_trgm_idx
    ON comments USING GIN (body gin_trgm_ops) WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS docs_title_trgm_idx
    ON docs USING GIN (title gin_trgm_ops) WHERE archived_at IS NULL;

CREATE INDEX IF NOT EXISTS docs_content_trgm_idx
    ON docs USING GIN (content gin_trgm_ops) WHERE archived_at IS NULL;

CREATE INDEX IF NOT EXISTS projects_name_trgm_idx
    ON projects USING GIN (name gin_trgm_ops);

CREATE INDEX IF NOT EXISTS projects_description_trgm_idx
    ON projects USING GIN (description gin_trgm_ops);

CREATE INDEX IF NOT EXISTS chat_messages_body_trgm_idx
    ON chat_messages USING GIN (body gin_trgm_ops) WHERE withdrawn_at IS NULL;

CREATE INDEX IF NOT EXISTS chats_title_trgm_idx
    ON chats USING GIN (title gin_trgm_ops) WHERE archived_at IS NULL AND doc_id IS NULL;

CREATE INDEX IF NOT EXISTS runs_workspace_created_idx
    ON runs (workspace_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS run_usage_workspace_run_idx
    ON run_usage (workspace_id, run_id);

CREATE INDEX IF NOT EXISTS issues_property_values_gin_idx
    ON issues USING GIN (property_values jsonb_path_ops) WHERE property_values <> '{}'::jsonb;

CREATE INDEX IF NOT EXISTS issues_workspace_status_pos_created_idx
    ON issues (workspace_id, status_key, position ASC, created_at DESC, id ASC);

CREATE INDEX IF NOT EXISTS issues_workspace_updated_desc_idx
    ON issues (workspace_id, updated_at DESC, id ASC);

CREATE INDEX IF NOT EXISTS issues_workspace_created_desc_idx
    ON issues (workspace_id, created_at DESC, id ASC);
