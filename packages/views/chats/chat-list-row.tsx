"use client";

import { paths, useArchiveChat, useChat, useRestoreChat, useSetChatPinned, useUpdateChat, type Agent, type ChatListItem } from "@baton/core";
import { Avatar, Badge, Button, Callout, Icon, Input, Menu, StatusDot } from "@baton/ui";
import { useRef, useState } from "react";
import { formatChatListDate, formatDateTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { chatErrorMessage } from "./chat-composer";

function ChatWaitingPreview({ chatId, agentName }: { chatId: string; agentName: string }) {
  const api = useApi();
  const workspace = useWorkspace();
  const { data } = useChat(api, workspace.id, chatId, { limit: 1 });
  return <span className="truncate">
    {data && !data.activeRun && data.queuedRuns.length === 0 ? t("chatWakeupWaitingPreview") : agentName}
  </span>;
}

export function ChatListRow({ chat, agent, agentName, runtimeOnline, canManage }: {
  chat: ChatListItem;
  agent?: Agent;
  agentName: string;
  runtimeOnline: boolean | null;
  canManage: boolean;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { pathname, push } = useNavigation();
  const pin = useSetChatPinned(api, workspace.id);
  const rename = useUpdateChat(api, workspace.id);
  const archive = useArchiveChat(api, workspace.id);
  const restore = useRestoreChat(api, workspace.id);
  const [titleDraft, setTitleDraft] = useState<string>();
  const renameTrigger = useRef<HTMLButtonElement>(null);
  const title = chat.title.trim() || agentName;
  const href = paths.chat(workspace.slug, chat.id);
  const dotTone = runtimeOnline === true ? "online" : runtimeOnline === false ? "offline" : undefined;
  const rowError = pin.error ?? archive.error ?? restore.error;

  function closeRename() {
    setTitleDraft(undefined);
    renameTrigger.current?.focus();
  }

  return (
    <li className={`min-w-0 rounded-control transition-colors ${pathname === href ? "bg-surface-subtle" : "hover:bg-canvas"}`}>
      <div className="relative flex min-w-0 items-center gap-2.5 px-3 py-2">
        <Avatar name={agentName} kind="agent" size="sm" className="mt-0.5"
          avatar={agent?.avatar} seed={agent?.id ?? chat.agentId} isChiefOfStaff={agent?.isChiefOfStaff}
          badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
        <div className="grid min-w-0 flex-1 gap-1">
          <div className="flex min-w-0 items-center gap-1.5">
            {chat.pinnedAt && <span role="img" aria-label={t("chatPinned")} title={t("chatPinned")} className="text-muted">
              <Icon className="size-3.5 shrink-0"><path transform="rotate(45 12 12)" d="M9 4h6v6l2 3v2H7v-2l2-3V4ZM12 15v5" /></Icon>
            </span>}
            {chat.unread && <span className="size-2 shrink-0 rounded-full bg-action" role="img" aria-label={t("chatUnread")} title={t("chatUnread")} />}
            <NavigationLink variant="title" className="min-w-0 flex-1 truncate text-[13.5px] after:absolute after:inset-0 after:rounded-control" href={href}>
              {title}
            </NavigationLink>
            <time className="relative hidden shrink-0 text-caption text-muted tabular-nums sm:block md:hidden lg:block"
              dateTime={chat.updatedAt} title={formatDateTime(chat.updatedAt)}>{formatChatListDate(chat.updatedAt)}</time>
          </div>
          <div className="flex min-w-0 items-center gap-2 text-caption text-muted">
            {chat.running
              ? <span className="inline-flex min-w-0 items-center gap-1.5 text-info-ink"><StatusDot tone="busy" className="motion-safe:animate-pulse" /><span className="truncate">{t("chatRowRunning")}</span></span>
              : chat.pendingWakeups > 0
                ? <ChatWaitingPreview chatId={chat.id} agentName={agentName} />
                : <span className="truncate">{agentName}</span>}
            {chat.visibility === "workspace" && <Badge tone="info">{t("chatVisibilityWorkspaceBadge")}</Badge>}
            {chat.archivedAt && <Badge tone="neutral">{t("chatArchivedBadge")}</Badge>}
          </div>
        </div>
        <Menu label={t("chatRowActions", { title })} align="end" className="z-10 shrink-0"
          icon={<Icon><circle cx="5" cy="12" r="1" /><circle cx="12" cy="12" r="1" /><circle cx="19" cy="12" r="1" /></Icon>}
          triggerClassName="size-7 min-h-7! p-0!"
          items={[
            { id: "pin", label: t(chat.pinnedAt ? "chatUnpin" : "chatPin"), disabled: pin.isPending,
              onSelect: () => pin.mutate({ chatId: chat.id, pinned: !chat.pinnedAt }) },
            ...(canManage ? [
              { id: "rename", label: t("chatRename"), onSelect: (trigger: HTMLButtonElement) => {
                rename.reset();
                renameTrigger.current = trigger;
                setTitleDraft(chat.title);
              } },
              { id: "archive", label: t(chat.archivedAt ? "chatRestore" : "chatArchive"),
                disabled: archive.isPending || restore.isPending,
                onSelect: () => chat.archivedAt ? restore.mutate(chat.id) : archive.mutate(chat.id) },
            ] : []),
            ...(agent ? [{ id: "settings", label: t("chatAgentSettings"), onSelect: () => push(paths.agent(workspace.slug, chat.agentId)) }] : []),
          ]} />
      </div>
      {titleDraft !== undefined && (
        <form className="flex flex-wrap items-center gap-1 px-3 pb-2"
          onKeyDown={event => { if (event.key === "Escape" && !rename.isPending) closeRename(); }}
          onSubmit={event => {
            event.preventDefault();
            const title = titleDraft.trim();
            if (!title) return;
            void rename.mutateAsync({ id: chat.id, input: { title } }).then(closeRename).catch(() => undefined);
          }}>
          <Input autoFocus aria-label={t("chatTitleLabel")} value={titleDraft} disabled={rename.isPending} className="h-8 min-w-0 flex-1"
            onChange={event => setTitleDraft(event.currentTarget.value)} />
          <Button type="submit" size="sm" loading={rename.isPending} disabled={!titleDraft.trim()}>{t("save")}</Button>
          <Button type="button" size="sm" variant="ghost" disabled={rename.isPending} onClick={closeRename}>{t("cancel")}</Button>
          {rename.error && <p role="alert" className="w-full text-caption text-danger-ink">{chatErrorMessage(rename.error)}</p>}
        </form>
      )}
      {rowError && <Callout tone="warning" role="alert">{chatErrorMessage(rowError)}</Callout>}
    </li>
  );
}
