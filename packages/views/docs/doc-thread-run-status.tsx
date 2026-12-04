import { paths, useStopChatRun, type Agent, type Run } from "@baton/core";
import { Avatar, Button, Callout } from "@baton/ui";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { agentName } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { RunLiveActivity } from "../shared/run-live-activity";
import { RunDuration } from "../shared/run-timing";

export function DocThreadRunStatus({ run, slug, agents, onStopped }: {
  run: Run; slug: string; agents?: readonly Agent[]; onStopped: () => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const { me } = useAuth();
  const { push } = useNavigation();
  const stop = useStopChatRun(api, workspaceId);
  const chatId = run.chatId;
  if (!chatId) return null;

  const agent = agents?.find(item => item.id === run.agentId);
  const name = agentName(run.agentId, agents);
  const logsHref = paths.chat(slug, chatId, { runId: run.id });
  const canStop = run.triggeredBy.type === "member" && run.triggeredBy.id === me.user.id;
  return <div className="grid gap-1" data-thread-run-status={run.status}>
    <RunLiveActivity run={run} chatId={chatId} onOpenFullLog={() => push(logsHref)} thread={{
      agent: <div className="flex min-w-0 items-center gap-1.5 text-caption">
        <Avatar kind="agent" name={name} avatar={agent?.avatar} seed={run.agentId} size="xs" isChiefOfStaff={agent?.isChiefOfStaff} />
        <span className="truncate font-medium text-ink">{name}</span>
        <span role="status" className="shrink-0 text-info-ink">
          {t(run.status === "running" ? "docThreadAgentRunning" : "docThreadAgentStarting")}
        </span>
      </div>,
      actions: <>
        <span className="text-caption text-muted tabular-nums" aria-label={t("runDuration")}>
          <RunDuration {...run} live startedAt={run.startedAt ?? run.claimedAt ?? run.createdAt} />
        </span>
        {canStop && <Button variant="ghost" size="sm" loading={stop.isPending} onClick={() => {
          void stop.mutateAsync({ chatId, runId: run.id }).then(onStopped, onStopped);
        }}>{t("runStop")}</Button>}
        <NavigationLink href={logsHref} className="text-caption text-info-ink">
          {t("docThreadViewRunLogs")}
        </NavigationLink>
      </>,
    }} />
    {stop.isError && <Callout tone="warning" role="alert">{errorMessage(stop.error)}</Callout>}
  </div>;
}
