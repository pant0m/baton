"use client";

import {
  canAdministerWorkspace,
  paths,
  useArchiveChat,
  useDeleteChat,
  useUpdateChat,
} from "@baton/core";
import { ArrowLeftIcon, Avatar, Badge, Button, Callout, ConfirmDialog, Input, Menu, StatusDot } from "@baton/ui";
import { useRef, useState } from "react";
import { t, useLanguage } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import { chatErrorMessage } from "./chat-composer";
import { ChatConversationAlerts, ChatConversationPane, useChatConversation } from "./chat-conversation";
import { ChatSynthesisDialog } from "./chat-synthesis-dialog";

export function ChatDetailPage({ id }: { id: string }) {
  useLanguage();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();
  const { push } = useNavigation();

  const updateChat = useUpdateChat(api, workspace.id);
  const archiveChat = useArchiveChat(api, workspace.id);
  const deleteChat = useDeleteChat(api, workspace.id);

  const [deletingId, setDeletingId] = useState<string>();
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [synthesisOpen, setSynthesisOpen] = useState(false);
  const [editingTitle, setEditingTitle] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");
  const [titleError, setTitleError] = useState<string>();
  const titleButtonRef = useRef<HTMLButtonElement>(null);

  const deleting = deletingId === id;
  const deleted = deleteChat.variables === id && deleteChat.isSuccess;

  const conversation = useChatConversation(id, { enabled: !deleting && !deleted });
  const {
    chatQuery, agentsQuery, runtimesQuery, membersQuery, detail, chat, notFound, agent, agentLabel, executor,
    draftStore, restoreChat,
  } = conversation;

  function openTitleEdit() {
    if (!chat) return;
    setTitleDraft(chat.title);
    setTitleError(undefined);
    updateChat.reset();
    setEditingTitle(true);
  }

  function cancelTitleEdit() {
    setEditingTitle(false);
    setTitleError(undefined);
    updateChat.reset();
    requestAnimationFrame(() => titleButtonRef.current?.focus());
  }

  function submitTitle() {
    const trimmed = titleDraft.trim();
    if (!trimmed) {
      setTitleError(t("chatTitleRequired"));
      return;
    }
    setTitleError(undefined);
    void updateChat.mutateAsync({ id, input: { title: trimmed } }).then(
      () => {
        setEditingTitle(false);
        requestAnimationFrame(() => titleButtonRef.current?.focus());
      },
      () => {},
    );
  }

  function handleConfirmDelete() {
    setDeletingId(id);
    void deleteChat.mutateAsync(id).then(
      () => {
        setConfirmingDelete(false);
        draftStore.getState().clearDraft({ purge: true });
        push(paths.chats(workspace.slug));
      },
      () => setDeletingId(current => (current === id ? undefined : current)),
    );
  }

  const headerError = archiveChat.isError
    ? chatErrorMessage(archiveChat.error)
    : restoreChat.isError
      ? chatErrorMessage(restoreChat.error)
      : updateChat.isError && !editingTitle
        ? chatErrorMessage(updateChat.error)
        : undefined;

  const backLink = (
    <div className="md:hidden">
      <NavigationLink variant="icon" className="-ms-1.5" href={paths.chats(workspace.slug)}>
        <ArrowLeftIcon />
        <span className="sr-only">{t("chatBackToList")}</span>
      </NavigationLink>
    </div>
  );

  if (notFound || !detail || !chat) {
    return (
      <section className="grid min-w-0 content-start gap-4 overflow-y-auto p-4 md:p-6">
        {backLink}
        {notFound ? (
          <Callout tone="warning" role="alert">{t("chatNotFound")}</Callout>
        ) : (
          <LoadFeedback
            queries={[
              chatQuery,
              ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError),
            ]}
          />
        )}
      </section>
    );
  }

  const headerDotTone = executor.runtimeOnline === true ? "online" : executor.runtimeOnline === false ? "offline" : undefined;
  const title = chat.title.trim() || agentLabel;
  const agentIdentity = <>
    <Avatar name={agentLabel} kind="agent" size="xs" avatar={agent?.avatar} seed={chat.agentId}
      isChiefOfStaff={agent?.isChiefOfStaff} badge={headerDotTone ? <StatusDot tone={headerDotTone} /> : undefined} />
    <span className="truncate text-control font-medium">{agentLabel}</span>
  </>;
  const canManageChat = !chat.docThreadId && (chat.ownerUserId === me.user.id || canAdministerWorkspace(workspace.role));

  return (
    <section data-chat-surface="" className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex h-12 min-h-12 shrink-0 items-center justify-between gap-3 border-b border-divider bg-surface px-4">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          {backLink}
          {agent ? <NavigationLink href={paths.agent(workspace.slug, chat.agentId)} className="flex min-w-0 items-center gap-1.5 text-muted no-underline! hover:text-ink">{agentIdentity}</NavigationLink>
            : <span className="flex min-w-0 items-center gap-1.5 text-muted">{agentIdentity}</span>}
          <span aria-hidden="true" className="text-muted/60">›</span>
              {editingTitle && canManageChat ? (
                <form
                  className="flex min-w-0 items-center gap-1"
                  onSubmit={event => {
                    event.preventDefault();
                    submitTitle();
                  }}
                >
                  <div className="min-w-0 flex-1">
                    <Input className="h-7" autoFocus
                      aria-label={t("chatTitleLabel")}
                      value={titleDraft}
                      disabled={updateChat.isPending}
                      aria-invalid={titleError ? true : undefined}
                      onChange={event => {
                        setTitleDraft(event.target.value);
                        if (titleError) setTitleError(undefined);
                      }}
                      onKeyDown={event => {
                        if (event.key === "Escape" && !event.nativeEvent.isComposing) {
                          event.preventDefault();
                          event.stopPropagation();
                          cancelTitleEdit();
                        }
                      }}
                    />
                  </div>
                  <Button type="submit" size="sm" loading={updateChat.isPending} disabled={!titleDraft.trim()}>{t("save")}</Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={updateChat.isPending}
                    onClick={cancelTitleEdit}
                  >
                    {t("cancel")}
                  </Button>
                </form>
              ) : (
                <div className="flex min-w-0 items-center gap-2">
                  <h2 className="min-w-0 truncate text-control font-semibold text-ink">{canManageChat
                    ? <button ref={titleButtonRef} type="button" className="block max-w-full cursor-pointer truncate rounded-control px-1 -mx-1 transition-colors hover:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action" onClick={openTitleEdit}>{title}</button>
                    : title}</h2>
                  {chat.visibility === "workspace" && (
                    <Badge tone="info">{t("chatVisibilityWorkspaceBadge")}</Badge>
                  )}
                  {chat.archivedAt && <Badge tone="neutral">{t("archived")}</Badge>}
                </div>
              )}
        </div>
        {!chat.docThreadId && <Menu label={t("moreActions")} icon="⋯" align="end" triggerClassName="size-7 min-h-0! p-0!"
          panelClassName={canManageChat ? "w-48 [&>button:last-child]:border-t [&>button:last-child]:border-divider [&>button:last-child]:text-danger-ink" : "w-48"}
          items={[
            ...(canManageChat ? [{ id: "rename", label: t("chatRename"), onSelect: openTitleEdit }] : []),
            ...(agent ? [{ id: "settings", label: t("chatAgentSettings"), onSelect: () => push(paths.agent(workspace.slug, chat.agentId)) }] : []),
            ...(detail.messages.length ? [{ id: "synthesis", label: t("chatSynthesisOpen"), onSelect: () => setSynthesisOpen(true) }] : []),
            ...(!chat.archivedAt && typeof api.createChatWakeup === "function" ? [{ id: "schedule", label: t("wakeupScheduleButton"), onSelect: conversation.openWakeupSchedule }] : []),
            ...(canManageChat && !chat.archivedAt ? [{ id: "share", label: t(chat.visibility === "workspace" ? "chatMakePrivate" : "chatMakeWorkspace"),
              disabled: updateChat.isPending, onSelect: () => updateChat.mutate({ id, input: { visibility: chat.visibility === "workspace" ? "private" : "workspace" } }) }] : []),
            ...(canManageChat ? [
              { id: "archive", label: t(chat.archivedAt ? "chatRestore" : "chatArchive"), disabled: archiveChat.isPending || restoreChat.isPending,
                onSelect: () => chat.archivedAt ? restoreChat.mutate(id) : archiveChat.mutate(id) },
              { id: "delete", label: t("chatDelete"), onSelect: () => { deleteChat.reset(); setConfirmingDelete(true); } },
            ] : []),
          ]} />}
      </header>
      {editingTitle && (titleError || updateChat.isError) && <p role="alert" className="px-4 text-caption text-error">{titleError ?? chatErrorMessage(updateChat.error)}</p>}
        {headerError && <Callout tone="warning" role="alert">{headerError}</Callout>}
        <ChatConversationAlerts conversation={conversation} />
        <LoadFeedback queries={[chatQuery, ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError)]} />

      <ChatConversationPane conversation={conversation} />

      {synthesisOpen && detail.messages.length > 0 && (
        <ChatSynthesisDialog
          chatId={chat.id}
          messages={detail.messages}
          onClose={() => setSynthesisOpen(false)}
        />
      )}

      {confirmingDelete && canManageChat && (
        <ConfirmDialog
          title={t("chatConfirmDelete")}
          cancelLabel={t("cancel")}
          danger
          pending={deleteChat.isPending}
          error={deleteChat.isError ? chatErrorMessage(deleteChat.error) : undefined}
          onClose={() => {
            deleteChat.reset();
            setConfirmingDelete(false);
          }}
          onConfirm={handleConfirmDelete}
        >
          <p className="text-muted">{t("chatDeleteWarning")}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
