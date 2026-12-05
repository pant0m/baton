"use client";

import { describeRunEventPayload, payloadObject, reconstructChatStream, useChatRunEvents, type ChatStreamTool, type RunEventPayload } from "@baton/core";
import { Badge, Callout, StatusDot } from "@baton/ui";
import { useEffect, useMemo, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { formatRunDuration } from "../runs/run-display";
import { errorMessage } from "../shared/error-message";
import { chatToolDurationMs } from "./chat-tool-duration";

export function ChatElapsedTime({ since, showLabel = false }: { since: string; showLabel?: boolean }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, []);
  const duration = t("runSeconds", { value: Math.max(0, Math.floor((now - Date.parse(since)) / 1_000)) });
  return <span aria-live="off" className="text-caption text-muted tabular-nums">
    {showLabel ? t("chatTurnElapsed", { duration }) : duration}
  </span>;
}

function summarizePayload(value: RunEventPayload): string {
  const item = Array.isArray(value) ? value[0] : value;
  const fields = payloadObject(item);
  const content = Array.isArray(fields?.content) ? payloadObject(fields.content[0])?.text : fields?.content;
  const detail = fields
    ? [fields.command, fields.path, fields.file_path, fields.query, fields.url, fields.text, content, fields.output, fields.message, fields.error]
      .find(entry => typeof entry === "string" && entry.trim()) ??
      Object.keys(fields).slice(0, 4).join(", ")
    : item;
  const summary = typeof detail === "string" ? detail.replace(/\s+/gu, " ").trim() : typeof detail === "number" || typeof detail === "boolean" ? String(detail) : "";
  return summary.length > 100 ? summary.slice(0, 100) + "…" : summary || "—";
}

function ToolPayload({ label, value }: { label: string; value: RunEventPayload }) {
  return <div className="grid gap-1">
    <p className="text-caption font-medium text-muted">{label}</p>
    <pre className="min-w-0 overflow-x-auto whitespace-pre-wrap wrap-anywhere font-mono text-caption">{describeRunEventPayload(value)}</pre>
  </div>;
}

function ToolStep({ tool, live }: { tool: ChatStreamTool; live: boolean }) {
  const [expanded, setExpanded] = useState(false);
  const started = tool.start;
  const duration = chatToolDurationMs(tool);
  const running = live && !tool.end && !tool.isError;
  const finished = Boolean(tool.end);
  const args = tool.args === undefined ? undefined : summarizePayload(tool.args);
  const result = tool.result === undefined ? undefined : summarizePayload(tool.result);

  return (
    <details className="min-w-0 border-b border-divider px-2 py-1.5 last:border-b-0"
      onToggle={event => setExpanded(event.currentTarget.open)}>
      <summary className="cursor-pointer rounded-control text-caption focus-visible:outline-2 focus-visible:outline-action">
        <span className="inline-flex max-w-full flex-wrap items-center gap-x-2 gap-y-1 align-middle">
          <span className="font-medium text-ink wrap-anywhere">{tool.name || t("chatStreamTool")}</span>
          <Badge tone={tool.isError ? "danger" : finished ? "success" : running ? "info" : "neutral"}>
            {t(tool.isError ? "chatStreamToolError" : finished ? "chatStreamToolCompleted" : running ? "chatStreamToolRunning" : "chatStreamToolInterrupted")}
          </Badge>
          {duration !== undefined
            ? <span className="text-muted tabular-nums">{formatRunDuration(duration)}</span>
            : running && started && <ChatElapsedTime since={started} />}
        </span>
        {args !== undefined && <span className="block truncate ps-4 text-muted">{t("chatStreamToolArgsSummary", { value: args })}</span>}
        {result !== undefined && <span className="block truncate ps-4 text-muted">{t("chatStreamToolResultSummary", { value: result })}</span>}
      </summary>
      {expanded && (
        <div className="mt-2 grid gap-2 ps-4">
          {tool.redacted && <p className="text-caption text-muted">{t("runToolDetailsHidden")}</p>}
          {tool.truncated && <p className="text-caption text-muted">{t("chatStreamToolTruncated")}</p>}
          {tool.args !== undefined && <ToolPayload label={t("chatStreamToolArgs")} value={tool.args} />}
          {tool.result !== undefined && <ToolPayload label={t("chatStreamToolResult")} value={tool.result} />}
        </div>
      )}
    </details>
  );
}

function SettledToolSteps({ chatId, runId }: { chatId: string; runId: string }) {
  const api = useApi();
  const workspace = useWorkspace();
  const query = useChatRunEvents(api, workspace.id, chatId, runId);
  const tools = useMemo(() => reconstructChatStream(query.data?.events ?? []).tools, [query.data]);
  if (query.isError) return <Callout tone="warning" role="alert">{errorMessage(query.error)}</Callout>;
  if (query.isPending) return <p className="p-2 text-caption text-muted">{t("loading")}</p>;
  return tools.map(tool => <ToolStep key={tool.id} tool={tool} live={false} />);
}

export function ChatToolSteps(props: { tools: readonly ChatStreamTool[] } | { chatId: string; runId: string; count: number }) {
  const live = "tools" in props;
  const [open, setOpen] = useState(live);
  const count = live ? props.tools.length : props.count;
  return (
    <details className="min-w-0 rounded-control border border-divider bg-surface-subtle/40 px-3 py-1.5"
      open={open} onToggle={event => setOpen(event.currentTarget.open)}>
      <summary className="cursor-pointer rounded-control py-0.5 text-caption text-muted focus-visible:outline-2 focus-visible:outline-action">
        <span>{t("chatRunMetaTools", { count })}</span>
        {live && <StatusDot tone="busy" className="ms-2 motion-safe:animate-pulse" />}
      </summary>
      {live ? props.tools.map(tool => <ToolStep key={tool.id} tool={tool} live />)
        : open && <SettledToolSteps chatId={props.chatId} runId={props.runId} />}
    </details>
  );
}
