"use client";

import {
  agentPromptRevisionQueryOptions, agentPromptRevisionsQueryOptions, useRollbackAgentPromptMutation,
  type Agent, type AgentConversationStarter, type AgentPromptRevisionSummary,
} from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { LineDiffView } from "../shared/line-diff-view";
import { LoadFeedback } from "../shared/load-feedback";
import { RevisionHistoryDialog, type RevisionDetailProps } from "../shared/revision-history";

type PromptSnapshot = {
  description: string;
  instructions: string;
  conversationStarters: readonly AgentConversationStarter[];
};

const emptyPrompt: PromptSnapshot = { description: "", instructions: "", conversationStarters: [] };

// One block per starter: its label, then the prompt indented beneath it.
function startersDiffText(starters: readonly AgentConversationStarter[]) {
  return starters.map(({ label, prompt }) => [label, ...prompt.split(/\r?\n/u).map(line => `  ${line}`)].join("\n")).join("\n");
}

function PromptDiff({ before, after, isChiefOfStaff }: { before: PromptSnapshot; after: PromptSnapshot; isChiefOfStaff: boolean }) {
  return (
    <div className="grid min-w-0 gap-5">
      <LineDiffView title={t("agentDescription")} before={before.description} after={after.description} />
      <LineDiffView title={t(isChiefOfStaff ? "agentWorkspaceNotesTitle" : "agentInstructions")}
        before={before.instructions} after={after.instructions} />
      <LineDiffView title={t("agentConversationStarters")}
        before={startersDiffText(before.conversationStarters)} after={startersDiffText(after.conversationStarters)} />
    </div>
  );
}

function PromptRevisionChanges({ agent, entry, previous, mode }: RevisionDetailProps<AgentPromptRevisionSummary> & { agent: Agent }) {
  const api = useApi();
  const workspace = useWorkspace();
  const target = useQuery(agentPromptRevisionQueryOptions(api, workspace.id, agent.id, entry.revision));
  const baseRevision = mode === "previous" ? previous?.revision : undefined;
  const base = useQuery({
    ...agentPromptRevisionQueryOptions(api, workspace.id, agent.id, baseRevision ?? entry.revision),
    enabled: baseRevision !== undefined,
  });
  const pending = baseRevision === undefined ? [target] : [target, base];
  if (!target.data || (baseRevision !== undefined && !base.data)) return <LoadFeedback queries={pending} />;
  const before = mode === "current" ? agent : baseRevision !== undefined && base.data ? base.data : emptyPrompt;
  return <PromptDiff before={before} after={target.data} isChiefOfStaff={agent.isChiefOfStaff} />;
}

export function AgentPromptHistoryDialog({ agent, canManage, unsavedEdits = false, onRestored, onClose }: {
  agent: Agent;
  canManage: boolean;
  /** The caller's form holds description or instruction edits that a restore replaces. */
  unsavedEdits?: boolean;
  onRestored?: (agent: Agent) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const list = useQuery(agentPromptRevisionsQueryOptions(api, workspace.id, agent.id));
  const rollback = useRollbackAgentPromptMutation(api, workspace.id);
  return (
    <RevisionHistoryDialog
      label={t("agentPromptHistoryTitle")}
      subject={agent.name}
      list={list}
      revisions={list.data?.revisions}
      currentSha256={list.data?.currentSha256}
      emptyText={t("revisionHistoryEmpty")}
      canRestore={canManage}
      restoreBody={entry => (
        <>
          <p>{t("agentPromptHistoryRestoreBody", { revision: entry.revision })}</p>
          {unsavedEdits && <p>{t("agentPromptHistoryRestoreUnsaved")}</p>}
        </>
      )}
      onRestore={entry => rollback.mutateAsync({ id: agent.id, revision: entry.revision }).then(restored => onRestored?.(restored))}
      renderDetail={props => <PromptRevisionChanges agent={agent} {...props} />}
      onClose={onClose}
    />
  );
}
