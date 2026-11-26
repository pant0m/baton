export * from "./cli-auth";

export const paths = {
  login: () => "/login",
  onboarding: () => "/onboarding",
  workspace: (slug: string) => `/${slug}`,
  projects: (slug: string) => `/${slug}/projects`,
  project: (slug: string, id: string) => `/${slug}/projects/${encodeURIComponent(id)}`,
  settingsTokens: (slug: string) => `/${slug}/settings/tokens`,
  settingsStatuses: (slug: string) => `/${slug}/settings/statuses`,
  settingsWorkflows: (slug: string) => `/${slug}/settings/workflows`,
  settingsWorkflow: (slug: string, id: string) => `/${slug}/settings/workflows/${encodeURIComponent(id)}`,
  settingsWorkflowNew: (slug: string) => `/${slug}/settings/workflows/new`,
  cliAuth: () => "/cli-auth",
} as const;
