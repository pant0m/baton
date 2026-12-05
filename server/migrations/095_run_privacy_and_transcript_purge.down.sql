ALTER TABLE runs
    DROP CONSTRAINT runs_transcript_purge_pair,
    DROP COLUMN transcript_purged_by,
    DROP COLUMN transcript_purged_at;

ALTER TABLE agents DROP COLUMN tool_details_visibility;
