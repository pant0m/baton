export * from "./cli-auth";

export const paths = {
  login: () => "/login",
  onboarding: () => "/onboarding",
  workspace: (slug: string) => `/${slug}`,
  settingsTokens: (slug: string) => `/${slug}/settings/tokens`,
  settingsStatuses: (slug: string) => `/${slug}/settings/statuses`,
  settingsWorkflows: (slug: string) => `/${slug}/settings/workflows`,
  settingsWorkflow: (slug: string, id: string) => `/${slug}/settings/workflows/${encodeURIComponent(id)}`,
  settingsWorkflowNew: (slug: string) => `/${slug}/settings/workflows/new`,
  cliAuth: () => "/cli-auth",
} as const;
