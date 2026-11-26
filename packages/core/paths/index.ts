export * from "./cli-auth";

export const paths = {
  login: () => "/login",
  onboarding: () => "/onboarding",
  workspace: (slug: string) => `/${slug}`,
  settingsTokens: (slug: string) => `/${slug}/settings/tokens`,
  cliAuth: () => "/cli-auth",
} as const;
