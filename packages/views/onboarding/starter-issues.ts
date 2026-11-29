import type { ApiClient } from "@baton/core";
import { t } from "../i18n";

const starterIssues = [
  ["starterIssueConnectTitle", "starterIssueConnectBody"],
  ["starterIssueAgentTitle", "starterIssueAgentBody"],
  ["starterIssueAssignTitle", "starterIssueAssignBody"],
] as const;

/**
 * Creates the onboarding issues in the new workspace through the normal issue API.
 * Issues are created one at a time so their numbers follow the reading order, then positioned
 * top-to-bottom on the board; the first failure stops the rest and rejects.
 */
export async function createStarterIssues(
  api: Pick<ApiClient, "createIssue"> & Partial<Pick<ApiClient, "moveIssue">>,
  workspaceId: string,
) {
  let previousId: string | undefined;
  for (const [title, description] of starterIssues) {
    const created = await api.createIssue({ title: t(title), description: t(description) }, { workspaceId });
    if (previousId && created?.id && created.statusKey && api.moveIssue) {
      await api.moveIssue(
        created.id,
        { statusKey: created.statusKey, beforeId: previousId, afterId: null },
        { workspaceId },
      );
    }
    if (created?.id) previousId = created.id;
  }
}
