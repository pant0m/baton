import type { Agent, Run } from "@baton/core";
import { Avatar, Button, TerminalIcon } from "@baton/ui";
import { t } from "../i18n";
import { RunDuration, RunRetryButton, RunStopButton, RunWaitReasonText } from "../runs/run-display";
import { agentName } from "../shared/actor-options";
import { useIsGuest } from "../platform/workspace-guard";
import { RunLiveActivity } from "../shared/run-live-activity";

export default function CommentRunActivity({ run, agents, onOpenFullLog, retry }: {
  run: Run; agents?: readonly Agent[]; onOpenFullLog: () => void; retry: boolean;
}) {
  const guest = useIsGuest();
  if (retry) return <RunRetryButton run={run} />;
  const name = agentName(run.agentId, agents);
  const agent = agents?.find(candidate => candidate.id === run.agentId);
  return <RunLiveActivity key={run.id} run={run} onOpenFullLog={onOpenFullLog} thread={{
    agent: <span className="inline-flex min-w-0 items-center gap-1.5 text-caption font-medium">
      <Avatar name={name} kind="agent" size="xs" seed={run.agentId} avatar={agent?.avatar} isChiefOfStaff={agent?.isChiefOfStaff} />
      <span className="truncate">{name}</span>
    </span>,
    actions: <>
      <RunWaitReasonText {...run} />
      <span className="text-caption text-muted tabular-nums" aria-label={t("runDuration")}>
        <RunDuration {...run} live startedAt={run.startedAt ?? run.claimedAt ?? run.createdAt} />
      </span>
      {!guest && <Button variant="ghost" size="sm" aria-label={t("runFullLog")} title={t("runFullLog")} onClick={onOpenFullLog}><TerminalIcon /></Button>}
      <RunStopButton run={run} size="sm" />
    </>,
  }} />;
}
