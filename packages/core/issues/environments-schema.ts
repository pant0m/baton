import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const IssueEnvironmentStateSchema = z.enum(["starting", "running", "stopped", "exited"]).catch("stopped");
export type IssueEnvironmentState = z.infer<typeof IssueEnvironmentStateSchema>;

export const IssueEnvironmentControlActionSchema = z.enum(["start", "stop", "restart"]);
export type IssueEnvironmentControlAction = z.infer<typeof IssueEnvironmentControlActionSchema>;

export const IssueEnvironmentSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  issue_id: z.string(),
  run_id: z.string().nullish().transform(value => value ?? null),
  runtime_id: z.string().nullish().transform(value => value ?? null),
  local_key: z.string().nullish().transform(value => value ?? ""),
  name: z.string(),
  label: z.string().nullish().transform(value => value ?? ""),
  kind: z.string().nullish().transform(value => value ?? ""),
  url: z.string().nullish().transform(value => value ?? ""),
  port: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  state: IssueEnvironmentStateSchema,
  detail: z.string().nullish().transform(value => value ?? ""),
  log_excerpt: z.string().nullish().transform(value => value ?? ""),
  controllable: z.boolean().optional().default(false),
  started_at: timestamp.nullish().transform(value => value ?? null),
  ended_at: timestamp.nullish().transform(value => value ?? null),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  workspace_id,
  issue_id,
  run_id,
  runtime_id,
  local_key,
  log_excerpt,
  started_at,
  ended_at,
  created_at,
  updated_at,
  ...env
}) => ({
  ...env,
  workspaceId: workspace_id,
  issueId: issue_id,
  runId: run_id,
  runtimeId: runtime_id,
  localKey: local_key,
  logExcerpt: log_excerpt,
  startedAt: started_at,
  endedAt: ended_at,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const DeclaredEnvironmentSpecSchema = z.object({
  name: z.string(),
  label: z.string().nullish().transform(value => value ?? ""),
  command: z.string().nullish().transform(value => value ?? ""),
  port: z.number().int().nonnegative().nullish().transform(value => value ?? undefined),
  runtime_id: z.string().nullish().transform(value => value ?? ""),
  machine_name: z.string().nullish().transform(value => value ?? ""),
}).transform(({ runtime_id, machine_name, ...spec }) => ({
  ...spec,
  runtimeId: runtime_id,
  machineName: machine_name,
}));

export const IssueEnvironmentListSchema = z.object({
  environments: z.array(IssueEnvironmentSchema).nullish().transform(items => items ?? []),
  specs: z.array(DeclaredEnvironmentSpecSchema).nullish().transform(items => items ?? []),
});

export const IssueEnvironmentLogsSchema = z.object({
  environment_id: z.string(),
  name: z.string().nullish().transform(value => value ?? ""),
  logs: z.string().nullish().transform(value => value ?? ""),
  truncated: z.boolean().optional().default(false),
}).transform(({ environment_id, ...rest }) => ({
  environmentId: environment_id,
  ...rest,
}));

export type IssueEnvironment = z.infer<typeof IssueEnvironmentSchema>;
export type DeclaredEnvironmentSpec = z.infer<typeof DeclaredEnvironmentSpecSchema>;
export type IssueEnvironmentList = z.infer<typeof IssueEnvironmentListSchema>;
export type IssueEnvironmentLogs = z.infer<typeof IssueEnvironmentLogsSchema>;

export interface ControlIssueEnvironmentInput {
  action: IssueEnvironmentControlAction;
  name?: string;
  environmentId?: string;
  runtimeId?: string;
}

export function controlIssueEnvironmentBody(input: ControlIssueEnvironmentInput) {
  return {
    action: input.action,
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.environmentId !== undefined ? { environment_id: input.environmentId } : {}),
    ...(input.runtimeId !== undefined ? { runtime_id: input.runtimeId } : {}),
  };
}
