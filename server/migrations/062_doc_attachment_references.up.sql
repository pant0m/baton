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

CREATE INDEX docs_attachment_refs_idx ON docs USING gin (doc_attachment_ids(content));
ALTER TABLE attachments ADD COLUMN used_in_document boolean NOT NULL DEFAULT false;

CREATE FUNCTION attachment_has_saved_reference(ws uuid, attachment uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM doc_revisions r WHERE r.workspace_id = ws AND doc_attachment_ids(r.content) @> ARRAY[attachment::text])
        OR EXISTS (SELECT FROM docs d WHERE d.workspace_id = ws AND doc_attachment_ids(d.content) @> ARRAY[attachment::text])
        OR EXISTS (SELECT FROM issue_deliverable_versions v WHERE v.workspace_id = ws AND v.attachment_id = attachment)
        OR EXISTS (SELECT FROM issue_deliverables d WHERE d.workspace_id = ws AND d.current_attachment_id = attachment)
$$;

UPDATE attachments a SET used_in_document = true
WHERE EXISTS (SELECT FROM doc_revisions r WHERE r.workspace_id=a.workspace_id AND doc_attachment_ids(r.content) @> ARRAY[a.id::text])
   OR EXISTS (SELECT FROM docs d WHERE d.workspace_id=a.workspace_id AND doc_attachment_ids(d.content) @> ARRAY[a.id::text]);

CREATE FUNCTION remember_document_attachments() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE attachments SET used_in_document = true WHERE id IN (
        SELECT a.id FROM attachments a WHERE a.workspace_id=NEW.workspace_id
          AND a.id = ANY(doc_attachment_ids(NEW.content)::uuid[]) AND NOT a.used_in_document
        ORDER BY a.id FOR UPDATE
    );
    RETURN NEW;
END
$$;
CREATE TRIGGER remember_revision_attachments AFTER INSERT OR UPDATE OF content ON doc_revisions
FOR EACH ROW WHEN (NEW.content LIKE '%/api/attachments/%') EXECUTE FUNCTION remember_document_attachments();
