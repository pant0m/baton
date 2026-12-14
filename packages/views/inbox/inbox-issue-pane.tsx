import { issueQueryOptions, paths, statusesQueryOptions, type InboxItem } from "@baton/core";
import { ArchiveIcon, Button, ClockIcon, CloseIcon, floatingBarEnterClassName, IconButton, Menu, MoreHorizontalIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, type ReactNode } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { EmbeddedIssueDetail } from "../issues/issue-page";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { statusLabel } from "../shared/status-label";
import { snoozeMenuItems, type InboxActionsProps } from "./inbox-actions";

/** Where a row went when it left the inbox while the member still had its issue open. */
export type InboxDeparture = { snoozedUntil?: string };

export default function InboxIssuePane({ item, issueId, controls, departure, showBar, snoozeRequest, restoring, onBack, onNext, onRestore }: {
  item: InboxItem;
  issueId: string;
  controls: InboxActionsProps;
  departure?: InboxDeparture;
  showBar: boolean;
  snoozeRequest: number;
  restoring: boolean;
  onBack: () => void;
  onNext: () => void;
  onRestore: () => void;
}) {
  const { slug } = useWorkspace();
  const header = <>
    <Button variant="secondary" size="sm" className="lg:hidden" onClick={onBack}>{t("inboxBackToList")}</Button>
    {item.issueIdentifier && <span className="rounded-control bg-surface px-2 py-0.5 font-mono text-caption font-medium tabular-nums text-muted ring-1 ring-inset ring-divider">
      {item.issueIdentifier}
    </span>}
    <NavigationLink variant="inline" className="text-caption" href={paths.issue(slug, item.issueIdentifier || issueId)}>
      {t("inboxOpenInIssuePage")}
    </NavigationLink>
    <IconButton size="sm" className="ml-auto max-lg:hidden" aria-label={t("close")} title={t("close")} onClick={onBack}>
      <CloseIcon />
    </IconButton>
  </>;
  return <section aria-label={t("inboxIssuePane")} className="min-w-0">
    <div key={issueId} className="transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">
      <EmbeddedIssueDetail issueRef={issueId} onDeleted={onBack} frame={{
        header,
        focusCommentId: item.details?.comment_id,
        bar: showBar ? fields => <InboxActionBar fields={fields} issueId={issueId} controls={controls} departure={departure}
          snoozeRequest={snoozeRequest} restoring={restoring} onNext={onNext} onRestore={onRestore} /> : undefined,
      }} />
    </div>
  </section>;
}

function Shortcut({ children }: { children: ReactNode }) {
  return <kbd className="ml-1.5 hidden rounded-control bg-surface-subtle px-1 font-mono text-dense text-muted @3xl:inline">{children}</kbd>;
}

function Label({ icon, text, shortcut }: { icon: ReactNode; text: string; shortcut?: string }) {
  return <span className="inline-flex items-center gap-1.5">
    {icon}
    <span className="hidden @xl:inline">{text}</span>
    {shortcut && <Shortcut>{shortcut}</Shortcut>}
  </span>;
}

function InboxActionBar({ fields, issueId, controls, departure, snoozeRequest, restoring, onNext, onRestore }: {
  fields: ReactNode;
  issueId: string;
  controls: InboxActionsProps;
  departure?: InboxDeparture;
  snoozeRequest: number;
  restoring: boolean;
  onNext: () => void;
  onRestore: () => void;
}) {
  const snooze = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const trigger = snooze.current?.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]');
    if (snoozeRequest && trigger?.getAttribute("aria-expanded") === "false") trigger.click();
  }, [snoozeRequest]);
  const { tab, busy } = controls;
  return <div role="toolbar" aria-label={t("inboxActionBar")}
    className={`sticky bottom-[calc(1rem+var(--shell-bottom-inset,0px)+var(--shell-launcher-inset,0px))] z-10 lg:bottom-4 flex max-w-full flex-wrap items-center justify-center gap-1 justify-self-center rounded-panel border border-divider bg-surface px-2 py-1.5 shadow-(--shadow-popover) ${floatingBarEnterClassName}`}>
    {departure ? <>
      <DepartureText issueId={issueId} departure={departure} />
      {/* Only the row comes back; a status change that archived it stays, so this is not called undo. */}
      <Button variant="ghost" size="sm" aria-keyshortcuts="Z" disabled={restoring} onClick={onRestore}>
        {t("inboxUnarchive")}<Shortcut>Z</Shortcut>
      </Button>
      <Button variant="primary" size="sm" aria-keyshortcuts="E" onClick={onNext}>
        {t("inboxNext")}<Shortcut>E</Shortcut>
      </Button>
    </> : <>
      {fields}
      <span aria-hidden="true" className="mx-1 h-5 w-px bg-divider" />
      {tab === "inbox" && <div ref={snooze}>
        <Menu label={t("inboxSnooze")} align="end" triggerClassName="min-h-7 px-2 py-1 text-caption"
          icon={<Label icon={<ClockIcon />} text={t("inboxSnooze")} shortcut="H" />}
          items={snoozeMenuItems(controls)} />
      </div>}
      {tab === "snoozed" && <Button variant="ghost" size="sm" disabled={busy} onClick={controls.onUnsnooze}>{t("inboxUnsnooze")}</Button>}
      <Button variant={tab === "archived" ? "secondary" : "primary"} size="sm" aria-keyshortcuts="E" disabled={busy}
        aria-label={t(tab === "archived" ? "inboxUnarchive" : "inboxArchive")} onClick={controls.onArchive}>
        <Label icon={<ArchiveIcon />} text={t(tab === "archived" ? "inboxUnarchive" : "inboxArchive")} shortcut="E" />
      </Button>
      {tab === "inbox" && <Menu label={t("moreActions")} align="end" icon={<MoreHorizontalIcon />} triggerClassName="min-h-7 px-2 py-1"
        items={[
          { id: "toggle-read", label: t(controls.unread ? "inboxMarkRead" : "inboxMarkUnread"), disabled: busy, onSelect: controls.onToggleRead },
          ...(controls.onUnsubscribeArchive
            ? [{ id: "unsubscribe-archive", label: t("inboxUnsubscribeArchive"), disabled: busy, onSelect: controls.onUnsubscribeArchive }]
            : []),
        ]} />}
    </>}
  </div>;
}

function DepartureText({ issueId, departure }: { issueId: string; departure: InboxDeparture }) {
  const api = useApi();
  const { id } = useWorkspace();
  const issue = useQuery(issueQueryOptions(api, id, issueId));
  const statuses = useQuery(statusesQueryOptions(api, id));
  const state = departure.snoozedUntil
    ? t("inboxLeftSnoozed", { time: formatDateTimeShort(departure.snoozedUntil) })
    : t("archived");
  const status = statuses.data?.statuses.find(item => item.key === issue.data?.statusKey);
  const finished = status && (status.category === "done" || status.category === "closed");
  return <span role="status" className="px-2 text-caption text-ink">
    {finished ? t("inboxLeftReason", { state, status: statusLabel(status) }) : state}
  </span>;
}
