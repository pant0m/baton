-- Who may read the inputs and outputs of an agent's tool calls in its run logs.
-- 'restricted' limits them to workspace owners and admins and the agent's
-- creator; everyone else still sees each call's name, status and duration.
ALTER TABLE agents ADD COLUMN tool_details_visibility text NOT NULL DEFAULT 'everyone'
    CHECK (tool_details_visibility IN ('everyone', 'restricted'));

-- Set when an owner or admin deletes a finished run's event log. The run's
-- status, timing, context receipt and usage stay.
ALTER TABLE runs
    ADD COLUMN transcript_purged_at timestamptz,
    ADD COLUMN transcript_purged_by uuid,
    ADD CONSTRAINT runs_transcript_purge_pair
        CHECK ((transcript_purged_at IS NULL) = (transcript_purged_by IS NULL));
