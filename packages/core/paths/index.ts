export * from "./cli-auth";

export function matchesSection(pathname: string, href: string): boolean {
  return pathname === href || pathname.startsWith(`${href}/`);
}

export const paths = {
  login: () => "/login",
  inviteAccept: (token: string) => `/invite/${encodeURIComponent(token)}`,
  onboarding: () => "/onboarding",
  workspace: (slug: string) => `/${slug}`,
  issues: (slug: string) => `/${slug}/issues`,
  myIssues: (slug: string) => `/${slug}/my-issues`,
  myReviews: (slug:string) => `/${slug}/reviews`,
  issue: (slug: string, identifier: string) => `/${slug}/issues/${encodeURIComponent(identifier)}`,
  projects: (slug: string) => `/${slug}/projects`,
  project: (slug: string, id: string) => `/${slug}/projects/${encodeURIComponent(id)}`,
  agents: (slug: string) => `/${slug}/agents`,
  agent: (slug: string, id: string) => `/${slug}/agents/${encodeURIComponent(id)}`,
  squads: (slug: string) => `/${slug}/squads`,
  squad: (slug: string, id: string) => `/${slug}/squads/${encodeURIComponent(id)}`,
  chats: (slug: string) => `/${slug}/chats`,
  chat: (slug: string, id: string) => `/${slug}/chats/${encodeURIComponent(id)}`,
  runtimes: (slug: string) => `/${slug}/runtimes`,
  skills: (slug: string) => `/${slug}/skills`,
  skill: (slug: string, id: string) => `/${slug}/skills/${encodeURIComponent(id)}`,
  mcpSettings: (slug: string) => `/${slug}/settings/mcp`,
  settingsWebhooks: (slug: string) => `/${slug}/settings/webhooks`,
  run: (slug: string, id: string) => `/${slug}/runs/${encodeURIComponent(id)}`,
  settings: (slug: string) => `/${slug}/settings`,
  settingsGeneral: (slug: string) => `/${slug}/settings/general`,
  settingsMembers: (slug: string) => `/${slug}/settings/members`,
  settingsLabels: (slug: string) => `/${slug}/settings/labels`,
  settingsProfile: (slug: string) => `/${slug}/settings/profile`,
  settingsTokens: (slug: string) => `/${slug}/settings/tokens`,
  settingsAppearance: (slug: string) => `/${slug}/settings/appearance`,
  settingsDesktop: (slug: string) => `/${slug}/settings/desktop`,
  settingsStatuses: (slug: string) => `/${slug}/settings/statuses`,
  settingsUsage: (slug: string) => `/${slug}/settings/usage`,
  settingsWorkflows: (slug: string) => `/${slug}/settings/workflows`,
  settingsWorkflow: (slug: string, id: string) => `/${slug}/settings/workflows/${encodeURIComponent(id)}`,
  settingsWorkflowNew: (slug: string) => `/${slug}/settings/workflows/new`,
  cliAuth: () => "/cli-auth",
} as const;
