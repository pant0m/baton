import type { ApiClient } from "@baton/core";
import { t } from "../i18n";

const starterIssues = [
  ["starterIssueConnectTitle", "starterIssueConnectBody"],
  ["starterIssueAgentTitle", "starterIssueAgentBody"],
  ["starterIssueAssignTitle", "starterIssueAssignBody"],
] as const;

/**
 * Creates the onboarding issues in the new workspace through the normal issue API.
 * Issues are created one at a time so their numbers follow the reading order; the first
 * failure stops the rest and rejects.
 */
export async function createStarterIssues(api: Pick<ApiClient, "createIssue">, workspaceId: string) {
  for (const [title, description] of starterIssues) {
    await api.createIssue({ title: t(title), description: t(description) }, { workspaceId });
  }
}
