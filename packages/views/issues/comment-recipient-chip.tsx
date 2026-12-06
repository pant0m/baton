import { commentRoutingPreviewQueryOptions, type Actor, type Agent } from "@baton/core";
import { Avatar, Button, ChevronsUpDownIcon } from "@baton/ui";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

const RecipientMenu = lazy(() => import("./comment-recipient-menu"));
const notePrefix = /^\s*\/note(?:\s+|$)/iu;
const chipClass = "min-w-0 max-w-full rounded-full border border-divider px-2 text-caption";

export default function CommentRecipientChip({ issueId, body, replyToId, assignee, agents, note, disabled, onNoteChange, onRoutedAgents }: {
  issueId: string;
  body: string;
  replyToId?: string;
  assignee?: Actor | null;
  agents?: readonly Agent[];
  note: boolean;
  disabled: boolean;
  onNoteChange: (note: boolean) => void;
  /** Receives the agents this comment will start or reach. */
  onRoutedAgents?: (agentIds: readonly string[]) => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const prefixNote = notePrefix.test(body);
  const draft = body.replace(notePrefix, "").trim();
  const [debounced, setDebounced] = useState("");
  const [menuFocus, setMenuFocus] = useState<"first" | "last">();
  useEffect(() => {
    if (draft === debounced) return;
    const timer = window.setTimeout(() => setDebounced(draft), 250);
    return () => window.clearTimeout(timer);
  }, [draft, debounced]);
  const preview = useQuery({
    ...commentRoutingPreviewQueryOptions(api, id, issueId, draft ? debounced : "", replyToId),
    placeholderData: keepPreviousData,
  });
  const recipients = preview.data?.recipients.filter(row => row.type !== "unknown" && row.outcome !== "unknown") ?? [];
  const routed = recipients.filter(row => row.outcome === "start" || row.outcome === "busy");
  const displayed = routed.length ? routed : recipients;
  const first = displayed[0];
  const agent = agents?.find(item => item.id === first?.id);
  const names = displayed.map(row => row.name).join("、");
  const busy = routed.filter(row => row.outcome === "busy").length;
  const starts = routed.length - busy;
  const optedOut = note || prefixNote;
  const outcome = !optedOut && busy && starts ? t("commentRecipientMixed", { start: starts, busy }) : t(optedOut ? "commentRecipientNoStart"
    : preview.isError ? "commentRecipientUnavailable"
    : busy ? "commentRecipientBusy"
    : routed.length ? "commentRecipientStart"
    : preview.isPending ? "commentRecipientLoading" : "commentRecipientNoTarget");
  const label = names ? `${names} · ${outcome}` : outcome;
  const routedAgents = optedOut ? "" : routed.flatMap(row => row.type === "agent" ? [row.id] : []).join(" ");
  useEffect(() => {
    onRoutedAgents?.(routedAgents ? routedAgents.split(" ") : []);
  }, [routedAgents, onRoutedAgents]);
  const icon = <span className="flex min-w-0 items-center gap-1.5">
    {first && <Avatar name={first.name} seed={first.id} kind={first.type === "agent" ? "agent" : "member"} size="xs"
      avatar={agent?.avatar} isChiefOfStaff={agent?.isChiefOfStaff} />}
    <span className="min-w-0 truncate" aria-live="polite">{label}</span>
    <ChevronsUpDownIcon />
  </span>;
  const trigger = <Button variant="ghost" size="sm" className={chipClass} aria-label={label} title={label}
    aria-haspopup="menu" aria-expanded={false} disabled={disabled} onClick={() => setMenuFocus("first")}
    onKeyDown={event => {
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        setMenuFocus(event.key === "ArrowUp" ? "last" : "first");
      }
    }}>{icon}</Button>;
  if (!menuFocus) return trigger;
  const assigneeTarget = first && first.type === assignee?.type && first.id === assignee.id;
  const heading = names && assigneeTarget ? t("commentRecipientAssignee", { name: names }) : names || t("commentRecipients");
  return <Suspense fallback={trigger}>
    <RecipientMenu label={label} icon={icon} heading={heading} note={optedOut} prefixNote={prefixNote}
      busy={busy > 0} disabled={disabled} initialFocus={menuFocus}
      className={chipClass} onNoteChange={onNoteChange} />
  </Suspense>;
}
