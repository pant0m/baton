import {
  useRunQuickActionMutation,
  type Agent, type QuickAction, type ResolvedIssueWorkflow, type RunQuickActionResult, type Squad, type Status,
} from "@baton/core";
import type { MenuItem } from "@baton/ui";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { useIssueStartConfirmation, type StartIssue } from "./issue-start-confirm";

export function quickActionResultText(action: QuickAction, result: RunQuickActionResult, statuses: readonly Status[]) {
  if (!result.movedStatusKey) return t("issueQuickActionsRan", { name: action.name });
  const found = statuses.find(item => item.key === result.movedStatusKey);
  return t("issueQuickActionsMoved", { name: action.name, status: found ? statusLabel(found) : statusKeyLabel(result.movedStatusKey) });
}

export function rankQuickActions(actions: readonly QuickAction[]): QuickAction[] {
  return [...actions].sort((a, b) => b.useCount - a.useCount);
}

/** Workspace actions first, then the member's private ones, each by use count. */
export function quickActionMenuItems(
  actions: readonly QuickAction[], onSelect: (action: QuickAction) => void, disabled = false,
): Extract<MenuItem, { onSelect: unknown }>[] {
  const ranked = rankQuickActions(actions);
  return [...ranked.filter(action => action.visibility !== "private"), ...ranked.filter(action => action.visibility === "private")]
    .map(action => ({
      id: `quick-action:${action.id}`,
      label: action.name,
      group: t(action.visibility === "private" ? "quickActionVisibilityPrivate" : "quickActionVisibilityWorkspace"),
      disabled,
      onSelect: () => onSelect(action),
    }));
}

/** Runs a quick action after the same backlog-exit confirmation as a status change. */
export function useQuickActionRunner(statuses: readonly Status[], agents?: readonly Agent[], squads?: readonly Squad[]) {
  const api = useApi();
  const { id } = useWorkspace();
  const mutation = useRunQuickActionMutation(api, id);
  const start = useIssueStartConfirmation(statuses, agents, squads);

  function run(issue: StartIssue & { id: string }, workflow: ResolvedIssueWorkflow, action: QuickAction, handlers: {
    onDone: (message: string) => void;
    onError: (cause: unknown) => void;
  }) {
    if (mutation.isPending) return;
    const apply = () => {
      mutation.reset();
      mutation.mutateAsync({ id: action.id, issueId: issue.id })
        .then(result => handlers.onDone(quickActionResultText(action, result, statuses)), handlers.onError);
    };
    if (!start.confirmBacklogExit([{ issue, workflow }], action.targetStatusKey, apply, { allowDefer: false })) apply();
  }

  return { run, dialog: start.dialog, pendingId: mutation.isPending ? mutation.variables?.id : undefined };
}
