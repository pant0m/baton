SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

-- Index references in immutable snapshots so orphan cleanup preserves images
-- needed by both the current document and a historical preview or restore.
CREATE FUNCTION doc_attachment_ids(body text) RETURNS text[]
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT ARRAY(SELECT lower(m[1]) FROM regexp_matches(body,
        '/api/attachments/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})', 'g') AS m)
$$;
CREATE INDEX doc_revisions_attachment_refs_idx ON doc_revisions USING gin (doc_attachment_ids(content));
