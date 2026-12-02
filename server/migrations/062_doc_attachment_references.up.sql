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

-- A literal attachment URL is text. Only an authorized reference grants
-- download access to readers of the document.
CREATE TABLE doc_attachment_grants (
    workspace_id uuid NOT NULL, doc_id uuid NOT NULL, attachment_id uuid NOT NULL,
    PRIMARY KEY (workspace_id, doc_id, attachment_id)
);
CREATE FUNCTION attachment_has_saved_reference(ws uuid, attachment uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT FROM doc_revisions r JOIN doc_attachment_grants g USING(workspace_id,doc_id) WHERE r.workspace_id = ws AND g.attachment_id=attachment AND doc_attachment_ids(r.content) @> ARRAY[attachment::text])
        OR EXISTS (SELECT FROM docs d JOIN doc_attachment_grants g ON g.workspace_id=d.workspace_id AND g.doc_id=d.id WHERE d.workspace_id = ws AND g.attachment_id=attachment AND doc_attachment_ids(d.content) @> ARRAY[attachment::text])
        OR EXISTS (SELECT FROM issue_deliverable_versions v WHERE v.workspace_id = ws AND v.attachment_id = attachment)
        OR EXISTS (SELECT FROM issue_deliverables d WHERE d.workspace_id = ws AND d.current_attachment_id = attachment)
$$;

UPDATE attachments a SET used_in_document = true
WHERE EXISTS (SELECT FROM doc_revisions r WHERE r.workspace_id=a.workspace_id AND doc_attachment_ids(r.content) @> ARRAY[a.id::text])
   OR EXISTS (SELECT FROM docs d WHERE d.workspace_id=a.workspace_id AND doc_attachment_ids(d.content) @> ARRAY[a.id::text]);

INSERT INTO doc_attachment_grants
SELECT r.workspace_id,r.doc_id,a.id FROM doc_revisions r
JOIN attachments a ON a.workspace_id=r.workspace_id AND a.id=ANY(doc_attachment_ids(r.content)::uuid[])
UNION SELECT d.workspace_id,d.id,a.id FROM docs d
JOIN attachments a ON a.workspace_id=d.workspace_id AND a.id=ANY(doc_attachment_ids(d.content)::uuid[])
ON CONFLICT DO NOTHING;
