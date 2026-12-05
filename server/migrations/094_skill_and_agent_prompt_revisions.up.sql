-- Append-only content history. A row is written in the transaction that holds the
-- skill or agent row lock, so revision numbers per skill or agent never race.
CREATE TABLE skill_revisions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    skill_id uuid NOT NULL,
    revision integer NOT NULL CHECK (revision >= 1),
    source_kind text NOT NULL
        CHECK (source_kind IN ('baseline', 'create', 'update', 'import', 'refresh', 'rollback')),
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    content text NOT NULL,
    files jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(files) = 'array'),
    content_sha256 text NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    created_by_type text NOT NULL CHECK (created_by_type IN ('member', 'agent')),
    created_by_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT skill_revisions_skill_revision_key UNIQUE (skill_id, revision)
);

CREATE INDEX skill_revisions_workspace_skill_idx
    ON skill_revisions (workspace_id, skill_id, revision DESC);

CREATE TABLE agent_prompt_revisions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    revision integer NOT NULL CHECK (revision >= 1),
    source_kind text NOT NULL CHECK (source_kind IN ('baseline', 'create', 'update', 'rollback')),
    description text NOT NULL DEFAULT '',
    instructions text NOT NULL DEFAULT '',
    conversation_starters jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(conversation_starters) = 'array'),
    content_sha256 text NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    created_by_type text NOT NULL CHECK (created_by_type IN ('member', 'agent')),
    created_by_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT agent_prompt_revisions_agent_revision_key UNIQUE (agent_id, revision)
);

CREATE INDEX agent_prompt_revisions_workspace_agent_idx
    ON agent_prompt_revisions (workspace_id, agent_id, revision DESC);
