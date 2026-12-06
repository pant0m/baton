import {
  actorKeyOf, applicableSteps, decodeActorKey, docQueryOptions, issueQueryOptions, issueTypesQueryOptions,
  membersQueryOptions, projectQueryOptions, statusesQueryOptions, useUpdateIssueMutation, workflowsQueryOptions,
  type InboxItem, type IssueDetail,
} from "@baton/core";
import { Button, Callout, Field, Select } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";
import { statusLabel } from "../shared/status-label";

export default function InboxTriagePanel({ item, target, targetLabel, onOpen, onClose, children }: {
  item: InboxItem;
  target?: string;
  targetLabel: string;
  onOpen: () => void;
  onClose: () => void;
  children: ReactNode;
}) {
  const heading = useId();
  const docId = item.details?.doc_id;
  return <section aria-labelledby={heading} className="grid min-w-0 gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
    <header className="flex flex-wrap items-center justify-between gap-2">
      <h2 id={heading} className="text-caption font-semibold text-muted">{t("inboxPreview")}</h2>
      <Button size="sm" variant="ghost" onClick={onClose}>{t("close")}</Button>
    </header>
    {docId ? <DocumentContext id={docId} /> : item.issueId ? <IssueContext id={item.issueId} /> : (
      <>
        <h3 className="text-heading font-semibold wrap-anywhere">{item.title || t("inboxKindDefault")}</h3>
        {item.body && <p className="text-control text-muted wrap-anywhere">{stripMarkdownPreview(item.body)}</p>}
      </>
    )}
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-divider pt-2">
      {children}
      {target && <NavigationLink variant="inline" className="px-1 text-caption" href={target} onClick={onOpen}>
        {targetLabel}
      </NavigationLink>}
    </div>
  </section>;
}

function DocumentContext({ id }: { id: string }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const query = useQuery(docQueryOptions(api, wsId, id));
  const doc = query.data;
  return <>
    <LoadFeedback queries={[query]} />
    {doc && <>
      <h3 className="text-heading font-semibold wrap-anywhere">{doc.title}</h3>
      {doc.content && <p className="line-clamp-5 text-control text-muted wrap-anywhere">{stripMarkdownPreview(doc.content)}</p>}
    </>}
  </>;
}

function IssueContext({ id }: { id: string }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const query = useQuery(issueQueryOptions(api, wsId, id));
  const issue = query.data;
  return <>
    <LoadFeedback queries={[query]} />
    {issue && <>
      <div className="grid min-w-0 gap-1">
        <span className="font-mono text-caption text-muted">{issue.identifier}</span>
        <h3 className="text-heading font-semibold wrap-anywhere">{issue.title}</h3>
        {issue.description && <p className="line-clamp-5 text-control text-muted wrap-anywhere">{stripMarkdownPreview(issue.description)}</p>}
      </div>
      <IssueTriageFields key={issue.id} issue={issue} />
    </>}
  </>;
}

function IssueTriageFields({ issue }: { issue: IssueDetail }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const statuses = useQuery(statusesQueryOptions(api, wsId));
  const workflows = useQuery(workflowsQueryOptions(api, wsId));
  const types = useQuery(issueTypesQueryOptions(api, wsId));
  const project = useQuery({ ...projectQueryOptions(api, wsId, issue.projectId ?? ""), enabled: Boolean(issue.projectId) });
  const members = useQuery(membersQueryOptions(api, wsId));
  const agents = useWorkspaceAgents();
  const squads = useWorkspaceSquads();
  const data = [statuses, workflows, types, ...(issue.projectId ? [project] : []), members, agents, squads];
  const change = useUpdateIssueMutation(api, wsId);
  const steps = applicableSteps({ ...issue, project: project.data }, workflows.data?.workflows, types.data?.issueTypes);
  const activeStatuses = steps?.map(step => step.statusKey) ?? [];
  const assignee = actorKeyOf(issue.assignee);
  const selectableAssignee = !issue.assignee ||
    (issue.assignee.type === "member" && members.data?.members.some(member => member.userId === issue.assignee?.id)) ||
    (issue.assignee.type === "agent" && agents.data?.agents.some(agent => agent.id === issue.assignee?.id && !agent.archivedAt)) ||
    (issue.assignee.type === "squad" && squads.data?.squads.some(squad => squad.id === issue.assignee?.id && !squad.archivedAt));

  return <div className="grid gap-2">
    <div className="grid min-w-0 gap-2 sm:grid-cols-2">
      <Field label={t("issueStatus")}>
        {control => <Select {...control} value={issue.statusKey} disabled={change.isPending || !activeStatuses.length}
          onChange={event => change.mutate({ id: issue.id, input: { statusKey: event.currentTarget.value } })}>
          {!activeStatuses.includes(issue.statusKey) && <option value={issue.statusKey}>{statusLabel(issue.statusKey)}</option>}
          {activeStatuses.map(key => <option key={key} value={key}>
            {statusLabel(statuses.data?.statuses.find(status => status.key === key) ?? key)}
          </option>)}
        </Select>}
      </Field>
      <Field label={t("issueAssignee")}>
        {control => <Select {...control} value={assignee} disabled={change.isPending || !members.data || !agents.data || !squads.data}
          onChange={event => {
            const value = event.currentTarget.value;
            const next = value ? decodeActorKey(value) : null;
            if (value && !next) return;
            change.mutate({ id: issue.id, input: { assignee: next ?? null } });
          }}>
          <option value="">{t("issueUnassigned")}</option>
          {!selectableAssignee && <option value={assignee} disabled>{t("inboxAssigneeUnavailable")}</option>}
          <ActorOptions members={members.data?.members} agents={agents.data?.agents} squads={squads.data?.squads} />
        </Select>}
      </Field>
    </div>
    <LoadFeedback queries={data} />
    {change.isError && <Callout tone="warning" role="alert">{errorMessage(change.error)}</Callout>}
  </div>;
}
