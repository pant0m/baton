export * from "./cli-auth";

export function matchesSection(pathname: string, href: string): boolean {
  return pathname === href || pathname.startsWith(`${href}/`);
}

export const paths = {
  login: () => "/login",
  inviteAccept: (token: string) => `/invite/${encodeURIComponent(token)}`,
  onboarding: () => "/onboarding",
  workspace: (slug: string) => `/${slug}`,
  extensions: (slug: string) => `/${slug}/x`,
  pluginPage: (slug: string, pluginId: string, pageId: string) => `/${slug}/x/${encodeURIComponent(pluginId)}/${encodeURIComponent(pageId)}`,
  dashboard: (slug: string) => `/${slug}/dashboard`,
  issues: (slug: string) => `/${slug}/issues`,
  issuesPreset: (slug: string, preset: "running" | "subscribed" | "unassigned_project") =>
    `/${slug}/issues?preset=${encodeURIComponent(preset)}`,
  views: (slug: string) => `/${slug}/views`,
  messageDraft: (slug: string, id: string) => `/${slug}/message-drafts/${encodeURIComponent(id)}`,
  inbox: (slug: string) => `/${slug}/inbox`,
  myIssues: (slug: string) => `/${slug}/my-issues`,
  myReviews: (slug:string) => `/${slug}/reviews`,
  issue: (slug: string, identifier: string) => `/${slug}/issues/${encodeURIComponent(identifier)}`,
  projects: (slug: string) => `/${slug}/projects`,
  project: (slug: string, id: string) => `/${slug}/projects/${encodeURIComponent(id)}`,
  docs: (slug: string) => `/${slug}/docs`,
  doc: (slug: string, id: string) => `/${slug}/docs/${encodeURIComponent(id)}`,
  agents: (slug: string) => `/${slug}/agents`,
  agent: (slug: string, id: string) => `/${slug}/agents/${encodeURIComponent(id)}`,
  squads: (slug: string) => `/${slug}/squads`,
  squad: (slug: string, id: string) => `/${slug}/squads/${encodeURIComponent(id)}`,
  member: (slug: string, userId: string) => `/${slug}/members/${encodeURIComponent(userId)}`,
  members: (slug: string) => `/${slug}/members`,
  usage: (slug: string) => `/${slug}/usage`,
  chats: (slug: string) => `/${slug}/chats`,
  chat: (slug: string, id: string, options?: { runId?: string | null }) => {
    const base = `/${slug}/chats/${encodeURIComponent(id)}`;
    return options?.runId ? `${base}?run=${encodeURIComponent(options.runId)}` : base;
  },
  runtimes: (slug: string) => `/${slug}/runtimes`,
  apps: (slug: string) => `/${slug}/apps`,
  skills: (slug: string) => `/${slug}/skills`,
  skill: (slug: string, id: string) => `/${slug}/skills/${encodeURIComponent(id)}`,
  mcpSettings: (slug: string) => `/${slug}/settings/mcp`,
  settingsWebhooks: (slug: string) => `/${slug}/settings/webhooks`,
  run: (slug: string, id: string) => `/${slug}/runs/${encodeURIComponent(id)}`,
  runCompare: (slug: string, leftRunId?: string, rightRunId?: string) => {
    const params = new URLSearchParams();
    if (leftRunId) params.set("left", leftRunId);
    if (rightRunId) params.set("right", rightRunId);
    const query = params.toString();
    return query ? `/${slug}/runs/compare?${query}` : `/${slug}/runs/compare`;
  },
  settings: (slug: string) => `/${slug}/settings`,
  settingsGeneral: (slug: string) => `/${slug}/settings/general`,
  settingsMembers: (slug: string) => `/${slug}/settings/members`,
  settingsLabels: (slug: string) => `/${slug}/settings/labels`,
  settingsIssueTypes: (slug: string) => `/${slug}/settings/issue-types`,
  settingsIssueProperties: (slug: string) => `/${slug}/settings/issue-properties`,
  settingsProfile: (slug: string) => `/${slug}/settings/profile`,
  settingsTokens: (slug: string) => `/${slug}/settings/tokens`,
  settingsAppearance: (slug: string) => `/${slug}/settings/appearance`,
  settingsCode: (slug: string) => `/${slug}/settings/code`,
  settingsNotifications: (slug: string) => `/${slug}/settings/notifications`,
  settingsDesktop: (slug: string) => `/${slug}/settings/desktop`,
  settingsStatuses: (slug: string) => `/${slug}/settings/statuses`,
  settingsUsage: (slug: string) => `/${slug}/settings/usage`,
  settingsWorkflows: (slug: string) => `/${slug}/settings/workflows`,
  settingsWorkflow: (slug: string, id: string) => `/${slug}/settings/workflows/${encodeURIComponent(id)}`,
  settingsWorkflowNew: (slug: string) => `/${slug}/settings/workflows/new`,
  settingsPlugins: (slug: string) => `/${slug}/settings/plugins`,
  settingsQuickActions: (slug: string) => `/${slug}/settings/quick-actions`,
  settingsAutopilots: (slug: string) => `/${slug}/settings/autopilots`,
  settingsSecurity: (slug: string) => `/${slug}/settings/security`,
  cliAuth: () => "/cli-auth",
} as const;
