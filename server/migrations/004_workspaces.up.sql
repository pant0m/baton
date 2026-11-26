CREATE TABLE workspaces (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    slug text NOT NULL UNIQUE,
    issue_prefix text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
