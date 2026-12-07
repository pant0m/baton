import type {
  PreviousRunFailure, Run, RunContextDaemonAck, RunContextExecution, RunContextMCPScope, RunContextMCPServer,
  RunContextReceipt as ContextReceipt, RunContextResourceKind, RunContextResourceMode, RunContextSquadMode,
  RunContextSquadRole, RunContextWorkspaceStrategy, VerificationCheckResult,
} from "@baton/core";
import { Badge, Callout, DataTable, TableBody, TableCell, TableHead, TableHeaderCell, TableRow } from "@baton/ui";
import { useId, useSyncExternalStore, type ReactNode } from "react";
import { thinkingLabel } from "../shared/agent-display";
import { formatCount, t, type MessageKey } from "../i18n";
import { RuntimeTimestamp } from "../shared/runtime-display";
import { statusKeyLabel } from "../shared/status-label";
import { formatCompactDuration } from "./run-display";

type CollabKey = MessageKey;

const strategyLabels = {
  local_worktree: "runContextStrategyLocalWorktree",
  docker_worktree: "runContextStrategyDockerWorktree",
  local_in_place: "runContextStrategyLocalInPlace",
  repo_worktree: "runContextStrategyRepoWorktree",
  scratch: "runContextStrategyScratch",
  chat: "runContextStrategyChat",
} as const satisfies Record<Exclude<RunContextWorkspaceStrategy, "unknown">, CollabKey>;
const resourceKindLabels = {
  local_directory: "runContextResourceDirectory", repository: "runContextResourceRepository",
} as const satisfies Record<Exclude<RunContextResourceKind, "unknown">, CollabKey>;
const resourceModeLabels = {
  worktree: "runContextResourceWorktree",
  docker_worktree: "runContextResourceDockerWorktree",
  in_place: "runContextResourceInPlace",
} as const satisfies Record<Exclude<RunContextResourceMode, "unknown">, CollabKey>;
const squadModeLabels = {
  leader_dispatch: "runContextSquadLeaderDispatch",
  direct_handoff: "runContextSquadDirectHandoff",
  parallel_review: "runContextSquadParallelReview",
  maker_checker: "runContextSquadMakerChecker",
} as const satisfies Record<Exclude<RunContextSquadMode, "unknown">, CollabKey>;
const squadRoleLabels = {
  leader: "runContextSquadLeader", member: "runContextSquadMember",
} as const satisfies Record<Exclude<RunContextSquadRole, "unknown">, CollabKey>;
const scopeLabels = {
  workspace: "runContextMcpWorkspace", agent_private: "runContextMcpAgentPrivate",
} as const satisfies Record<Exclude<RunContextMCPScope, "unknown">, CollabKey>;

function label<K extends string>(labels: Readonly<Record<K, CollabKey>>, value: K | "unknown"): string {
  return value === "unknown" ? t("runUnknown") : t(labels[value]);
}

const injected = (value: boolean) => t(value ? "runContextInjected" : "runContextNone");

function sessionLabel(execution: RunContextExecution, ack: RunContextDaemonAck | null) {
  if (ack?.sessionResumed) return t("runContextSessionResumed");
  if (execution.sessionRequested && !ack) return t("runContextSessionRequested");
  return t("runContextSessionNew");
}

function runModeLabel(mode: RunContextExecution["runMode"]) {
  if (mode === "rpc") return t("runContextRunModeRpc");
  if (mode === "json") return t("runContextRunModeJson");
  return t("runUnknown");
}

const chipClass = "rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-caption wrap-anywhere";

function Mono({ children }: { children: ReactNode }) {
  return <code className={chipClass}>{children}</code>;
}

function KeyChips({ keys, label: listLabel }: { keys: readonly string[]; label: string }) {
  if (!keys.length) return <span className="text-muted">{t("runContextNone")}</span>;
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
  return <p className="text-muted">{t("runContextNone")}</p>;
}

function AckStrip({ ack }: { ack: RunContextDaemonAck }) {
  return <dl aria-label={t("runContextAck")}
    className="grid gap-x-6 gap-y-3 rounded-control bg-surface-subtle/60 px-4 py-3 sm:grid-cols-2 lg:grid-cols-4">
    <Field term={t("runContextWorkspace")}>{label(strategyLabels, ack.workspaceStrategy)}</Field>
    <Field term={t("runContextBranch")}>
      {ack.worktreeBranch ? <Mono>{ack.worktreeBranch}</Mono> : <span className="text-muted">{t("runContextNone")}</span>}
    </Field>
    <Field term={t("runContextStagedSkills")}>{t("runContextSkillCount", { count: ack.stagedSkillCount })}</Field>
    <Field term={t("runContextAckAt")}><RuntimeTimestamp value={ack.receivedAt} /></Field>
  </dl>;
}

function ExecutionGroup({ receipt }: { receipt: ContextReceipt }) {
  const { execution } = receipt;
  return <Group title={t("runContextExecution")}>
    <dl className="grid gap-3 sm:grid-cols-2">
      <Field term={t("runContextModel")}>
        {execution.model ? <Mono>{execution.model}</Mono> : <span className="text-muted">{t("runContextModelDefault")}</span>}
      </Field>
      <Field term={t("runContextThinking")}>
        {execution.thinkingLevel ? thinkingLabel(execution.thinkingLevel) : t("runContextThinkingDefault")}
      </Field>
      <Field term={t("runContextRunMode")}>{runModeLabel(execution.runMode)}</Field>
      <Field term={t("runContextSession")}>{sessionLabel(execution, receipt.daemonAck)}</Field>
      <Field term={t("runContextInstructions")}>{injected(execution.hasInstructions)}</Field>
      <Field term={t("runContextCustomArgs")}>{t("runContextArgCount", { count: execution.customArgsCount })}</Field>
      <Field term={t("runContextInputs")}>
        <span>{t("runContextInputsCount", { count: receipt.bundledInputsCount })}</span>
        {receipt.inputsTruncated && <Badge tone="warning">{t("runContextInputsTruncated")}</Badge>}
      </Field>
      <Field term={t("runContextEnvKeys")}>
        <KeyChips keys={execution.envVarKeys} label={t("runContextEnvKeys")} />
        {execution.envVarKeys.length > 0 && <span className="text-caption text-muted">{t("runContextKeysOnly")}</span>}
      </Field>
    </dl>
  </Group>;
}

function CollaborationGroup({ receipt }: { receipt: ContextReceipt }) {
  const { issue, project, workflowStep, squad } = receipt;
  return <Group title={t("runContextCollaboration")}>
    {!issue && !project && !workflowStep && !squad && <Empty />}
    {(issue || project) && <dl className="grid gap-3">
      {issue && <Field term={t("runContextIssue")}>
        <Mono>{issue.identifier}</Mono>
        <span className="min-w-0 wrap-anywhere">{issue.title}</span>
      </Field>}
      {project && <Field term={t("runContextProject")}>{project.name}</Field>}
      {project && <Field term={t("runContextResources")}>
        {project.resources.length ? <ul className="grid w-full min-w-0 gap-1.5">
          {project.resources.map(resource => <li key={resource.id} className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="min-w-0 wrap-anywhere">{resource.label}</span>
            <Badge tone="neutral">{label(resourceKindLabels, resource.kind)}</Badge>
            {resource.mode && <Badge tone="info">{label(resourceModeLabels, resource.mode)}</Badge>}
          </li>)}
        </ul> : <span className="text-muted">{t("runContextNone")}</span>}
      </Field>}
    </dl>}
    {workflowStep && <div className="grid gap-2 border-t border-divider pt-3">
      <h4 className="text-caption font-semibold text-muted">{t("runContextWorkflowStep")}</h4>
      <dl className="grid gap-3 sm:grid-cols-2">
        <Field term={t("runContextStage")}>{statusKeyLabel(workflowStep.statusKey)}</Field>
        <Field term={t("runContextStepInstructions")}>{injected(workflowStep.hasInstructions)}</Field>
        <Field term={t("runContextNextStatus")}>
          {workflowStep.nextStatusKey ? statusKeyLabel(workflowStep.nextStatusKey) : t("runContextNone")}
        </Field>
        <Field term={t("runContextBackStatus")}>
          {workflowStep.backStatusKey ? statusKeyLabel(workflowStep.backStatusKey) : t("runContextNone")}
        </Field>
      </dl>
    </div>}
    {squad && <div className="grid gap-2 border-t border-divider pt-3">
      <h4 className="text-caption font-semibold text-muted">{t("runContextSquad")}</h4>
      <dl className="grid gap-3 sm:grid-cols-2">
        <Field term={t("runContextSquadName")}>{squad.name}</Field>
        <Field term={t("runContextSquadMode")}>{label(squadModeLabels, squad.mode)}</Field>
        <Field term={t("runContextSquadRole")}>
          <span>{label(squadRoleLabels, squad.role)}</span>
          {squad.isGuest && <Badge tone="neutral">{t("runContextSquadGuest")}</Badge>}
        </Field>
        <Field term={t("runContextSquadMembers")}>{t("runContextSquadMemberCount", { count: squad.memberCount })}</Field>
        <Field term={t("runContextSquadInstructions")}>{injected(squad.hasInstructions)}</Field>
      </dl>
    </div>}
  </Group>;
}

function SkillsGroup({ receipt }: { receipt: ContextReceipt }) {
  return <Group title={t("runContextSkills")}>
    {receipt.skills.length ? <ul className="flex min-w-0 flex-wrap gap-2">
      {receipt.skills.map(skill => <li key={skill.id}
        className="flex min-w-0 items-center gap-2 rounded-control border border-divider bg-canvas px-2 py-1">
        <span className="font-medium wrap-anywhere">{skill.name}</span>
        {skill.fileCount > 0 && <span className="text-caption text-muted">
          {t("runContextSkillFiles", { count: skill.fileCount })}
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
      {server.envKeys.length > 0 && <Field term={t("runContextMcpEnvKeys")}>
        <KeyChips keys={server.envKeys} label={`${server.name} ${t("runContextMcpEnvKeys")}`} />
      </Field>}
      {server.headerKeys.length > 0 && <Field term={t("runContextMcpHeaderKeys")}>
        <KeyChips keys={server.headerKeys} label={`${server.name} ${t("runContextMcpHeaderKeys")}`} />
      </Field>}
    </dl>}
  </li>;
}

function MCPGroup({ receipt }: { receipt: ContextReceipt }) {
  return <Group title={t("runContextMcp")}>
    {receipt.mcpServers.length ? <ul className="divide-y divide-divider">
      {receipt.mcpServers.map(server => <MCPServerRow key={`${server.scope}:${server.name}`} server={server} />)}
    </ul> : <Empty />}
  </Group>;
}

function PreviousFailureGroup({ failure }: { failure: PreviousRunFailure }) {
  const id = useId();
  return <section aria-labelledby={id} className="grid min-w-0 content-start gap-3 rounded-control border border-divider p-4">
    <div className="flex flex-wrap items-center gap-2">
      <h3 id={id} className="text-body font-semibold">{t("runContextPreviousFailure")}</h3>
      {failure.repeated && <Badge tone="warning">{t("runContextPreviousFailureRepeated")}</Badge>}
    </div>
    <ul className="divide-y divide-divider">
      {failure.checks.map((check, index) => (
        <li key={`${check.name}:${index}`} className="grid min-w-0 gap-1.5 py-2 first:pt-0 last:pb-0">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="font-medium wrap-anywhere">{check.name}</span>
            {check.fromIssue && <Badge tone="neutral">{t("runVerificationFromIssue")}</Badge>}
            <Badge tone="danger" className="font-mono tabular-nums">
              {t("runContextPreviousFailureExitCode", { code: formatCount(check.exitCode) })}
            </Badge>
          </div>
          {check.outputSnippet && (
            <details className="text-caption">
              <summary className="cursor-pointer text-muted hover:text-ink">
                {t("runVerificationShowOutput")}
              </summary>
              <pre className="mt-1.5 max-h-48 overflow-auto rounded-control border border-divider bg-canvas p-2 font-mono text-dense whitespace-pre-wrap wrap-anywhere">
                {check.outputSnippet}
              </pre>
            </details>
          )}
        </li>
      ))}
    </ul>
    <dl className="grid gap-2 border-t border-divider pt-3">
      <Field term={t("runContextPreviousFailureFiles")}>
        <KeyChips keys={failure.changedFiles} label={t("runContextPreviousFailureFiles")} />
      </Field>
    </dl>
  </section>;
}

type CheckKey = string;
const checkKey = (item: VerificationCheckResult): CheckKey => `${item.fromIssue ? "issue" : "project"}:${item.name}`;

// A check that already passed before the work started proves nothing about the work, so it is not counted.
// A later run holds no baseline rows of its own; the server marks the checks that passed before the issue's first run.
function checksPassedBeforeWork(results: readonly VerificationCheckResult[]) {
  const keys = new Set<CheckKey>();
  for (const item of results) {
    if ((item.baseline && item.passed) || item.passedAtBaseline) keys.add(checkKey(item));
  }
  return keys;
}

export function summarizeLatestVerificationResults(results: readonly VerificationCheckResult[]) {
  const passedBefore = checksPassedBeforeWork(results);
  const latest = new Map<CheckKey, VerificationCheckResult>();
  for (const item of results) {
    const key = checkKey(item);
    if (item.baseline || passedBefore.has(key)) continue;
    const prev = latest.get(key);
    if (!prev || item.attempt >= prev.attempt) {
      latest.set(key, item);
    }
  }
  let passed = 0;
  for (const item of latest.values()) {
    if (item.passed) passed++;
  }
  return { passed, total: latest.size };
}

// The stacked layout only exists on narrow screens, so the table stays the single copy in the DOM elsewhere.
const tableQuery = "(min-width: 40rem)";
function subscribeTable(onChange: () => void) {
  const media = window.matchMedia?.(tableQuery);
  media?.addEventListener("change", onChange);
  return () => media?.removeEventListener("change", onChange);
}
const fitsTable = () => window.matchMedia?.(tableQuery).matches ?? true;
const tableOnServer = () => true;

function VerificationOutput({ check }: { check: VerificationCheckResult }) {
  return check.outputSnippet ? (
    <details className="text-caption">
      <summary className="cursor-pointer text-muted hover:text-ink">
        {t("runVerificationShowOutput")}
      </summary>
      <pre className="mt-1.5 max-h-48 overflow-auto rounded-control border border-divider bg-canvas p-2 font-mono text-dense whitespace-pre-wrap wrap-anywhere">
        {check.outputSnippet}
      </pre>
    </details>
  ) : (
    <span className="text-caption text-muted">{t("runContextNone")}</span>
  );
}

function VerificationAttempt({ check }: { check: VerificationCheckResult }) {
  return check.baseline ? t("runVerificationBaseline") : t("runVerificationAttemptValue", { count: check.attempt });
}

function VerificationStatusBadge({ check }: { check: VerificationCheckResult }) {
  return <Badge tone={check.passed ? "success" : "danger"}>
    {t(check.passed ? "runVerificationPassed" : "runVerificationFailed")}
  </Badge>;
}

function VerificationTable({ results, passedBefore }: {
  results: readonly VerificationCheckResult[];
  passedBefore: ReadonlySet<CheckKey>;
}) {
  return (
    <DataTable density="compact">
      <TableHead>
        <TableHeaderCell>{t("runVerificationCheck")}</TableHeaderCell>
        <TableHeaderCell>{t("runVerificationStatus")}</TableHeaderCell>
        <TableHeaderCell align="end">{t("runVerificationExitCode")}</TableHeaderCell>
        <TableHeaderCell align="end">{t("runVerificationDuration")}</TableHeaderCell>
        <TableHeaderCell align="end">{t("runVerificationAttempt")}</TableHeaderCell>
        <TableHeaderCell>{t("runVerificationOutput")}</TableHeaderCell>
      </TableHead>
      <TableBody>
        {results.map((check, index) => (
          <TableRow key={`${check.name}:${check.attempt}:${index}`}>
            <TableHeaderCell scope="row" className="font-medium wrap-anywhere">
              {check.name}
              {check.fromIssue && <Badge tone="neutral" className="ms-1.5">{t("runVerificationFromIssue")}</Badge>}
              {!check.baseline && passedBefore.has(checkKey(check)) && (
                <p className="text-caption font-normal text-muted">{t("issueDoneCheckPassedAtBaseline")}</p>
              )}
            </TableHeaderCell>
            <TableCell className="whitespace-nowrap"><VerificationStatusBadge check={check} /></TableCell>
            <TableCell numeric>
              <code className="font-mono text-caption">{formatCount(check.exitCode)}</code>
            </TableCell>
            <TableCell numeric className="whitespace-nowrap">
              {formatCompactDuration(check.durationMs)}
            </TableCell>
            <TableCell numeric className="whitespace-nowrap"><VerificationAttempt check={check} /></TableCell>
            <TableCell className="min-w-44"><VerificationOutput check={check} /></TableCell>
          </TableRow>
        ))}
      </TableBody>
    </DataTable>
  );
}

function VerificationList({ results, passedBefore }: {
  results: readonly VerificationCheckResult[];
  passedBefore: ReadonlySet<CheckKey>;
}) {
  return (
    <ul className="divide-y divide-divider rounded-control border border-divider">
      {results.map((check, index) => (
        <li key={`${check.name}:${check.attempt}:${index}`} className="grid min-w-0 gap-1.5 p-3">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="font-medium wrap-anywhere">{check.name}</span>
            {check.fromIssue && <Badge tone="neutral">{t("runVerificationFromIssue")}</Badge>}
          </div>
          {!check.baseline && passedBefore.has(checkKey(check)) && (
            <p className="text-caption text-muted">{t("issueDoneCheckPassedAtBaseline")}</p>
          )}
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted">
            <VerificationStatusBadge check={check} />
            <span><VerificationAttempt check={check} /></span>
            <span className="tabular-nums">
              {t("runVerificationExitCode")} <code className="font-mono">{formatCount(check.exitCode)}</code>
            </span>
            <span className="tabular-nums">{formatCompactDuration(check.durationMs)}</span>
          </div>
          <VerificationOutput check={check} />
        </li>
      ))}
    </ul>
  );
}

export function RunVerificationResults({ results }: { results: readonly VerificationCheckResult[] }) {
  const headingId = useId();
  const table = useSyncExternalStore(subscribeTable, fitsTable, tableOnServer);
  if (!results.length) return null;
  const { passed: passedCount, total } = summarizeLatestVerificationResults(results);
  const allPassed = passedCount === total;
  const passedBefore = checksPassedBeforeWork(results);

  return (
    <section
      aria-labelledby={headingId}
      className="grid min-w-0 gap-3 rounded-control border border-divider bg-surface p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 id={headingId} className="text-body font-semibold text-ink">
          {t("runVerificationHeading")}
        </h3>
        {total > 0 && (
          <Badge tone={allPassed ? "success" : "danger"}>
            {t("runVerificationSummary", { passed: passedCount, total })}
          </Badge>
        )}
      </div>
      {table
        ? <VerificationTable results={results} passedBefore={passedBefore} />
        : <VerificationList results={results} passedBefore={passedBefore} />}
    </section>
  );
}

export function RunContextReceipt({ run }: {
  run: Pick<Run, "status" | "contextReceipt"> & { verificationResults?: Run["verificationResults"] };
}) {
  const headingId = useId();
  const receipt = run.contextReceipt;
  const ack = receipt?.daemonAck ?? null;
  const verificationResults = run.verificationResults?.length
    ? run.verificationResults
    : (receipt?.verificationResults ?? []);
  return <section aria-labelledby={headingId}
    className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
    <header className="grid min-w-0 gap-1">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h2 id={headingId} className="text-heading font-semibold">{t("runContext")}</h2>
        {receipt && <Badge tone={ack ? "success" : "info"}>{t(ack ? "runContextAcked" : "runContextAwaitingAck")}</Badge>}
        {receipt && <span className="text-caption text-muted">
          <RuntimeTimestamp value={ack?.receivedAt ?? receipt.recordedAt} />
        </span>}
      </div>
      <p className="text-caption text-muted">{t("runContextHint")}</p>
    </header>
    {receipt ? <>
      {ack ? <AckStrip ack={ack} /> : <Callout tone="info" role="status">{t("runContextAwaitingAckHint")}</Callout>}
      <div className="grid min-w-0 gap-4 md:grid-cols-2">
        <ExecutionGroup receipt={receipt} />
        <CollaborationGroup receipt={receipt} />
        <SkillsGroup receipt={receipt} />
        <MCPGroup receipt={receipt} />
      </div>
      {receipt.previousFailure && receipt.previousFailure.checks.length > 0 && (
        <PreviousFailureGroup failure={receipt.previousFailure} />
      )}
    </> : <p className="text-muted">{t(run.status === "queued" ? "runContextQueued" : "runContextMissing")}</p>}
    {verificationResults.length > 0 && <RunVerificationResults results={verificationResults} />}
  </section>;
}
