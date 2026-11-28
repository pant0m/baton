CREATE TABLE workspace_usage_budgets (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    period text NOT NULL DEFAULT '30d' CHECK (period IN ('7d', '30d')),
    token_limit bigint CHECK (token_limit IS NULL OR token_limit > 0),
    cost_usd_limit double precision CHECK (cost_usd_limit IS NULL OR cost_usd_limit > 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);
