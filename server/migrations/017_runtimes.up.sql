CREATE TABLE runtimes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    machine_id text NOT NULL,
    machine_name text NOT NULL,
    cli_kind text NOT NULL,
    cli_version text NOT NULL DEFAULT '',
    max_concurrency int NOT NULL DEFAULT 20,
    daemon_secret_hash text NOT NULL,
    boot_id uuid NOT NULL,
    generation bigint NOT NULL DEFAULT 1,
    last_heartbeat_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX runtimes_workspace_machine_cli ON runtimes (workspace_id, machine_id, cli_kind);
CREATE INDEX runtimes_workspace_heartbeat ON runtimes (workspace_id, last_heartbeat_at);
