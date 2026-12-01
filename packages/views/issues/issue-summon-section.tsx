import {
  decodeActorKey, issueSummonsQueryOptions, paths, RunStatusSchema, useSummonIssueMutation,
  type Agent, type IssueDetail, type Member,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Select, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { RunStatusBadge } from "../runs/run-display";
import { findById } from "../shared/actor-directory";
import { ActorOptions, isSquadSelectable, useWorkspaceSquads } from "../shared/actor-options";
import { AgentDispatchHealthHint, useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { actorLabel, IssueTime } from "./issue-display";

export function IssueSummonSection({ issue, members, membersTruncated, agents }: {
  issue: IssueDetail;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
  const [open, setOpen] = useState(false);
  const query = useQuery(issueSummonsQueryOptions(api, id, issue.id));
  const summons = query.data?.summons ?? [];
  const wantsSquads = summons.some(summon => summon.target.type === "squad");
  const squadsQuery = useWorkspaceSquads(open || wantsSquads);
  const squads = squadsQuery.data?.squads;
  const workload = useAgentWorkload(open);

  return <section aria-labelledby={heading} className="grid min-w-0 gap-3 border-t border-divider pt-4">
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
      <div className="grid min-w-0 flex-1 basis-56 gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <h2 id={heading} className="text-heading font-semibold">{t("summonSectionHeading")}</h2>
          {summons.length > 0 && <Badge>{summons.length}</Badge>}
        </div>
        <p className="text-caption text-muted">{t("summonSectionHelp")}</p>
      </div>
      <Button variant="secondary" size="sm" onClick={() => setOpen(true)}>{t("summonOpenButton")}</Button>
    </div>
    <LoadFeedback queries={[query]} />
    {summons.length > 0 && <ul className="divide-y divide-divider rounded-control border border-divider">
      {summons.map(summon => {
        const { target } = summon;
        const agent = target.type === "agent" ? findById(agents, target.id) : undefined;
        const name = actorLabel(target, members, membersTruncated, agents, squads);
        const runId = summon.latestRunId ?? summon.initialRunId;
        return <li key={summon.id} className="grid min-w-0 gap-1.5 px-3 py-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2 text-caption">
            <div className="flex min-w-0 items-center gap-2">
              <Avatar kind={target.type === "squad" ? "squad" : target.type === "member" ? "member" : "agent"}
                name={name} seed={target.id} avatar={agent?.avatar} isChiefOfStaff={agent?.isChiefOfStaff} size="xs" />
              <span className="font-medium text-ink wrap-anywhere">{name}</span>
            </div>
            <div className="flex flex-wrap items-center gap-2 text-muted">
              {summon.latestRunStatus && <RunStatusBadge status={RunStatusSchema.parse(summon.latestRunStatus)} />}
              <IssueTime value={summon.createdAt} />
            </div>
          </div>
          {summon.promptPreview && <p className="text-control text-muted wrap-anywhere">{summon.promptPreview}</p>}
          <div className="flex flex-wrap gap-x-3 gap-y-1 text-caption">
            <NavigationLink href={paths.chat(slug, summon.chatId)}>{t("summonOpenChat")}</NavigationLink>
            {runId && <NavigationLink href={paths.chat(slug, summon.chatId, { runId })}>{t("summonOpenRun")}</NavigationLink>}
          </div>
        </li>;
      })}
    </ul>}
    {open && <SummonDialog issueId={issue.id} agents={agents} squadsQuery={squadsQuery}
      workload={workload} onClose={() => setOpen(false)} />}
  </section>;
}

function SummonDialog({ issueId, agents, squadsQuery, workload, onClose }: {
  issueId: string;
  agents?: readonly Agent[];
  squadsQuery: ReturnType<typeof useWorkspaceSquads>;
  workload: ReturnType<typeof useAgentWorkload>;
  onClose: () => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const summon = useSummonIssueMutation(api, id);
  const [selection, setSelection] = useState("");
  const [prompt, setPrompt] = useState("");
  const squads = squadsQuery.data?.squads;
  const target = decodeActorKey(selection, ["agent", "squad"]);
  const selectedAgent = target?.type === "agent" ? findById(agents, target.id) : undefined;
  const selectedSquad = target?.type === "squad" ? findById(squads, target.id) : undefined;
  const selectable = selectedAgent?.archivedAt === null || (selectedSquad && isSquadSelectable(selectedSquad, agents));

  return <Dialog title={t("summonOpenButton")} onClose={onClose} busy={summon.isPending}>
    <DialogForm onSubmit={event => {
      event.preventDefault();
      if (!target || !selectable || !prompt.trim() || summon.isPending) return;
      summon.mutate({ issueId, input: { target, prompt: prompt.trim() } }, { onSuccess: onClose });
    }}>
      <DialogBody>
        <div className="grid gap-3">
          <Field label={t("summonTargetLabel")}>
            {props => <Select {...props} required autoFocus disabled={summon.isPending} value={selectable ? selection : ""}
              onChange={event => setSelection(event.target.value)}>
              <option value="">{t("summonTargetPlaceholder")}</option>
              <ActorOptions agents={agents} squads={squads} workload={workload} />
            </Select>}
          </Field>
          <LoadFeedback queries={[squadsQuery]} />
          {selectedAgent && selectable && <AgentDispatchHealthHint workload={workload.get(selectedAgent.id)} model={selectedAgent.model} />}
          <Field label={t("summonPromptLabel")}>
            {props => <Textarea {...props} required rows={4} value={prompt} disabled={summon.isPending}
              onChange={event => setPrompt(event.target.value)} />}
          </Field>
          {summon.isError && <Callout tone="warning" role="alert">{errorMessage(summon.error)}</Callout>}
        </div>
      </DialogBody>
      <DialogFooter>
        <Button type="submit" disabled={!selectable || !prompt.trim()} loading={summon.isPending}>{t("summonSubmit")}</Button>
        <Button variant="secondary" disabled={summon.isPending} onClick={onClose}>{t("cancel")}</Button>
      </DialogFooter>
    </DialogForm>
  </Dialog>;
}
