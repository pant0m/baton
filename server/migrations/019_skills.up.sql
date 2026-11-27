CREATE TABLE skills (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    content text NOT NULL,
    source_kind text NOT NULL CHECK (source_kind IN ('manual', 'upload', 'github', 'runtime')),
    source_url text NOT NULL DEFAULT '',
    source_ref text NOT NULL DEFAULT '',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX skills_workspace_name_idx ON skills (workspace_id, lower(name));

CREATE TABLE skill_files (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    skill_id uuid NOT NULL,
    rel_path text NOT NULL,
    content text NOT NULL,
    size_bytes int NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX skill_files_skill_path_idx ON skill_files (skill_id, rel_path);

CREATE TABLE agent_skills (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    skill_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, skill_id)
);
CREATE INDEX agent_skills_workspace_skill_idx ON agent_skills (workspace_id, skill_id);
