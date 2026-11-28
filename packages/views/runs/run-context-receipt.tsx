import type {
  Run, RunContextDaemonAck, RunContextExecution, RunContextMCPScope, RunContextMCPServer, RunContextReceipt as ContextReceipt,
  RunContextResourceKind, RunContextResourceMode, RunContextSquadMode, RunContextSquadRole, RunContextWorkspaceStrategy,
} from "@baton/core";
import { Badge, Callout } from "@baton/ui";
import { useId, type ReactNode } from "react";
import { thinkingLabel } from "../agents/agent-display";
import { format, t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";
import { RuntimeTimestamp } from "../runtimes/runtime-display";
import { statusKeyLabel } from "../status-label";

type CollabKey = Parameters<typeof tCollab>[0];

const strategyLabels = {
  local_worktree: "runContextStrategyLocalWorktree",
  local_in_place: "runContextStrategyLocalInPlace",
  repo_worktree: "runContextStrategyRepoWorktree",
  scratch: "runContextStrategyScratch",
  chat: "runContextStrategyChat",
} as const satisfies Record<Exclude<RunContextWorkspaceStrategy, "unknown">, CollabKey>;
const resourceKindLabels = {
  local_directory: "runContextResourceDirectory", repository: "runContextResourceRepository",
} as const satisfies Record<Exclude<RunContextResourceKind, "unknown">, CollabKey>;
const resourceModeLabels = {
  worktree: "runContextResourceWorktree", in_place: "runContextResourceInPlace",
} as const satisfies Record<Exclude<RunContextResourceMode, "unknown">, CollabKey>;
const squadModeLabels = {
  leader_dispatch: "runContextSquadLeaderDispatch", direct_handoff: "runContextSquadDirectHandoff",
} as const satisfies Record<Exclude<RunContextSquadMode, "unknown">, CollabKey>;
const squadRoleLabels = {
  leader: "runContextSquadLeader", member: "runContextSquadMember",
} as const satisfies Record<Exclude<RunContextSquadRole, "unknown">, CollabKey>;
const scopeLabels = {
  workspace: "runContextMcpWorkspace", agent_private: "runContextMcpAgentPrivate",
} as const satisfies Record<Exclude<RunContextMCPScope, "unknown">, CollabKey>;

function label<K extends string>(labels: Readonly<Record<K, CollabKey>>, value: K | "unknown"): string {
  return value === "unknown" ? t("runUnknown") : tCollab(labels[value]);
}

const injected = (value: boolean) => tCollab(value ? "runContextInjected" : "runContextNone");

function sessionLabel(execution: RunContextExecution, ack: RunContextDaemonAck | null) {
  if (ack?.sessionResumed) return tCollab("runContextSessionResumed");
  if (execution.sessionRequested && !ack) return tCollab("runContextSessionRequested");
  return tCollab("runContextSessionNew");
}

function runModeLabel(mode: RunContextExecution["runMode"]) {
  if (mode === "rpc") return tCollab("runContextRunModeRpc");
  if (mode === "json") return tCollab("runContextRunModeJson");
  return t("runUnknown");
}

const chipClass = "rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-caption wrap-anywhere";

function Mono({ children }: { children: ReactNode }) {
  return <code className={chipClass}>{children}</code>;
}

function KeyChips({ keys, label: listLabel }: { keys: readonly string[]; label: string }) {
  if (!keys.length) return <span className="text-muted">{tCollab("runContextNone")}</span>;
  return <ul aria-label={listLabel} className="flex min-w-0 flex-wrap gap-1.5">
    {keys.map(key => <li key={key} className="min-w-0"><Mono>{key}</Mono></li>)}
  </ul>;
}

function Field({ term, children }: { term: string; children: ReactNode }) {
  return <div className="grid min-w-0 content-start gap-1">
    <dt className="text-caption text-muted">{term}</dt>
    <dd className="flex min-w-0 flex-wrap items-center gap-1.5 wrap-anywhere">{children}</dd>
  </div>;
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return <section aria-labelledby={id} className="grid min-w-0 content-start gap-3 rounded-control border border-divider p-4">
    <h3 id={id} className="text-body font-semibold">{title}</h3>
    {children}
  </section>;
}

function Empty() {
  return <p className="text-muted">{tCollab("runContextNone")}</p>;
}

function AckStrip({ ack }: { ack: RunContextDaemonAck }) {
  return <dl aria-label={tCollab("runContextAck")}
    className="grid gap-x-6 gap-y-3 rounded-control bg-surface-subtle/60 px-4 py-3 sm:grid-cols-2 lg:grid-cols-4">
    <Field term={tCollab("runContextWorkspace")}>{label(strategyLabels, ack.workspaceStrategy)}</Field>
    <Field term={tCollab("runContextBranch")}>
      {ack.worktreeBranch ? <Mono>{ack.worktreeBranch}</Mono> : <span className="text-muted">{tCollab("runContextNone")}</span>}
    </Field>
    <Field term={tCollab("runContextStagedSkills")}>{format(tCollab("runContextSkillCount"), { count: ack.stagedSkillCount })}</Field>
    <Field term={tCollab("runContextAckAt")}><RuntimeTimestamp value={ack.receivedAt} /></Field>
  </dl>;
}

function ExecutionGroup({ receipt }: { receipt: ContextReceipt }) {
  const { execution } = receipt;
  return <Group title={tCollab("runContextExecution")}>
    <dl className="grid gap-3 sm:grid-cols-2">
      <Field term={tCollab("runContextModel")}>
        {execution.model ? <Mono>{execution.model}</Mono> : <span className="text-muted">{tCollab("runContextModelDefault")}</span>}
      </Field>
      <Field term={tCollab("runContextThinking")}>
        {execution.thinkingLevel ? thinkingLabel(execution.thinkingLevel) : tCollab("runContextThinkingDefault")}
      </Field>
      <Field term={tCollab("runContextRunMode")}>{runModeLabel(execution.runMode)}</Field>
      <Field term={tCollab("runContextSession")}>{sessionLabel(execution, receipt.daemonAck)}</Field>
      <Field term={tCollab("runContextInstructions")}>{injected(execution.hasInstructions)}</Field>
      <Field term={tCollab("runContextCustomArgs")}>{format(tCollab("runContextItemCount"), { count: execution.customArgsCount })}</Field>
      <Field term={tCollab("runContextInputs")}>
        <span>{format(tCollab("runContextInputsCount"), { count: receipt.bundledInputsCount })}</span>
        {receipt.inputsTruncated && <Badge tone="warning">{tCollab("runContextInputsTruncated")}</Badge>}
      </Field>
      <Field term={tCollab("runContextEnvKeys")}>
        <KeyChips keys={execution.envVarKeys} label={tCollab("runContextEnvKeys")} />
        {execution.envVarKeys.length > 0 && <span className="text-caption text-muted">{tCollab("runContextKeysOnly")}</span>}
      </Field>
    </dl>
  </Group>;
}

function CollaborationGroup({ receipt }: { receipt: ContextReceipt }) {
  const { issue, project, workflowStep, squad } = receipt;
  return <Group title={tCollab("runContextCollaboration")}>
    {!issue && !project && !workflowStep && !squad && <Empty />}
    {(issue || project) && <dl className="grid gap-3">
      {issue && <Field term={tCollab("runContextIssue")}>
        <Mono>{issue.identifier}</Mono>
        <span className="min-w-0 wrap-anywhere">{issue.title}</span>
      </Field>}
      {project && <Field term={tCollab("runContextProject")}>{project.name}</Field>}
      {project && <Field term={tCollab("runContextResources")}>
        {project.resources.length ? <ul className="grid w-full min-w-0 gap-1.5">
          {project.resources.map(resource => <li key={resource.id} className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="min-w-0 wrap-anywhere">{resource.label}</span>
            <Badge tone="neutral">{label(resourceKindLabels, resource.kind)}</Badge>
            {resource.mode && <Badge tone="info">{label(resourceModeLabels, resource.mode)}</Badge>}
          </li>)}
        </ul> : <span className="text-muted">{tCollab("runContextNone")}</span>}
      </Field>}
    </dl>}
    {workflowStep && <div className="grid gap-2 border-t border-divider pt-3">
      <h4 className="text-caption font-semibold text-muted">{tCollab("runContextWorkflowStep")}</h4>
      <dl className="grid gap-3 sm:grid-cols-2">
        <Field term={tCollab("runContextStage")}>{statusKeyLabel(workflowStep.statusKey)}</Field>
        <Field term={tCollab("runContextStepInstructions")}>{injected(workflowStep.hasInstructions)}</Field>
        <Field term={tCollab("runContextNextStatus")}>
          {workflowStep.nextStatusKey ? statusKeyLabel(workflowStep.nextStatusKey) : tCollab("runContextNone")}
        </Field>
        <Field term={tCollab("runContextBackStatus")}>
          {workflowStep.backStatusKey ? statusKeyLabel(workflowStep.backStatusKey) : tCollab("runContextNone")}
        </Field>
      </dl>
    </div>}
    {squad && <div className="grid gap-2 border-t border-divider pt-3">
      <h4 className="text-caption font-semibold text-muted">{tCollab("runContextSquad")}</h4>
      <dl className="grid gap-3 sm:grid-cols-2">
        <Field term={tCollab("runContextSquadName")}>{squad.name}</Field>
        <Field term={tCollab("runContextSquadMode")}>{label(squadModeLabels, squad.mode)}</Field>
        <Field term={tCollab("runContextSquadRole")}>
          <span>{label(squadRoleLabels, squad.role)}</span>
          {squad.isGuest && <Badge tone="neutral">{tCollab("runContextSquadGuest")}</Badge>}
        </Field>
        <Field term={tCollab("runContextSquadMembers")}>{format(tCollab("runContextSquadMemberCount"), { count: squad.memberCount })}</Field>
        <Field term={tCollab("runContextSquadInstructions")}>{injected(squad.hasInstructions)}</Field>
      </dl>
    </div>}
  </Group>;
}

function SkillsGroup({ receipt }: { receipt: ContextReceipt }) {
  return <Group title={tCollab("runContextSkills")}>
    {receipt.skills.length ? <ul className="flex min-w-0 flex-wrap gap-2">
      {receipt.skills.map(skill => <li key={skill.id}
        className="flex min-w-0 items-center gap-2 rounded-control border border-divider bg-canvas px-2 py-1">
        <span className="font-medium wrap-anywhere">{skill.name}</span>
        {skill.fileCount > 0 && <span className="text-caption text-muted">
          {format(tCollab("runContextSkillFiles"), { count: skill.fileCount })}
        </span>}
      </li>)}
    </ul> : <Empty />}
  </Group>;
}

function MCPServerRow({ server }: { server: RunContextMCPServer }) {
  return <li className="grid min-w-0 gap-2 py-2.5 first:pt-0 last:pb-0">
    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
      <span className="font-medium wrap-anywhere">{server.name}</span>
      <Badge tone="info">{label(scopeLabels, server.scope)}</Badge>
      <Badge tone="neutral">{server.transport === "unknown" ? t("runUnknown") : server.transport}</Badge>
    </div>
    {(server.envKeys.length > 0 || server.headerKeys.length > 0) && <dl className="grid gap-2 text-caption">
      {server.envKeys.length > 0 && <Field term={tCollab("runContextMcpEnvKeys")}>
        <KeyChips keys={server.envKeys} label={`${server.name} ${tCollab("runContextMcpEnvKeys")}`} />
      </Field>}
      {server.headerKeys.length > 0 && <Field term={tCollab("runContextMcpHeaderKeys")}>
        <KeyChips keys={server.headerKeys} label={`${server.name} ${tCollab("runContextMcpHeaderKeys")}`} />
      </Field>}
    </dl>}
  </li>;
}

function MCPGroup({ receipt }: { receipt: ContextReceipt }) {
  return <Group title={tCollab("runContextMcp")}>
    {receipt.mcpServers.length ? <ul className="divide-y divide-divider">
      {receipt.mcpServers.map(server => <MCPServerRow key={`${server.scope}:${server.name}`} server={server} />)}
    </ul> : <Empty />}
  </Group>;
}

export function RunContextReceipt({ run }: { run: Pick<Run, "status" | "contextReceipt"> }) {
  const headingId = useId();
  const receipt = run.contextReceipt;
  const ack = receipt?.daemonAck ?? null;
  return <section aria-labelledby={headingId}
    className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
    <header className="grid min-w-0 gap-1">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h2 id={headingId} className="text-heading font-semibold">{tCollab("runContext")}</h2>
        {receipt && <Badge tone={ack ? "success" : "info"}>{tCollab(ack ? "runContextAcked" : "runContextAwaitingAck")}</Badge>}
        {receipt && <span className="text-caption text-muted">
          <RuntimeTimestamp value={ack?.receivedAt ?? receipt.recordedAt} />
        </span>}
      </div>
      <p className="text-caption text-muted">{tCollab("runContextHint")}</p>
    </header>
    {receipt ? <>
      {ack ? <AckStrip ack={ack} /> : <Callout tone="info" role="status">{tCollab("runContextAwaitingAckHint")}</Callout>}
      <div className="grid min-w-0 gap-4 md:grid-cols-2">
        <ExecutionGroup receipt={receipt} />
        <CollaborationGroup receipt={receipt} />
        <SkillsGroup receipt={receipt} />
        <MCPGroup receipt={receipt} />
      </div>
    </> : <p className="text-muted">{tCollab(run.status === "queued" ? "runContextQueued" : "runContextMissing")}</p>}
  </section>;
}
