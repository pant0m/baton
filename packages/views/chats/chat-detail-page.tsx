"use client";

import {
  paths,
  useArchiveChat,
  useDeleteChat,
  useUpdateChat,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, ConfirmDialog, Input, StatusDot } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeCLIBadge, RuntimeStatus } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { chatErrorMessage } from "./chat-composer";
import { ChatConversationAlerts, ChatConversationPane, useChatConversation } from "./chat-conversation";
import { ChatSynthesisDialog } from "./chat-synthesis-dialog";

export function ChatDetailPage({ id }: { id: string }) {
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

  const deleting = deletingId === id;
  const deleted = deleteChat.variables === id && deleteChat.isSuccess;

  const conversation = useChatConversation(id, { enabled: !deleting && !deleted });
  const {
    chatQuery, agentsQuery, runtimesQuery, membersQuery, detail, chat, notFound, agent, runtime, agentLabel, executor,
    draftStore, restoreChat,
  } = conversation;

  function openTitleEdit() {
    if (!chat) return;
    setTitleDraft(chat.title);
    setTitleError(undefined);
    updateChat.reset();
    setEditingTitle(true);
  }

  function submitTitle() {
    const trimmed = titleDraft.trim();
    if (!trimmed) {
      setTitleError(t("chatTitleRequired"));
      return;
    }
    setTitleError(undefined);
    updateChat.mutate(
      { id, input: { title: trimmed } },
      {
        onSuccess: () => {
          setEditingTitle(false);
        },
      },
    );
  }

  function handleConfirmDelete() {
    setDeletingId(id);
    deleteChat.mutate(id, {
      onError: () => {
        setDeletingId(current => (current === id ? undefined : current));
      },
      onSuccess: () => {
        setConfirmingDelete(false);
        draftStore.getState().clearDraft({ purge: true });
        push(paths.chats(workspace.slug));
      },
    });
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
      <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.chats(workspace.slug)}>{t("chatBackToList")}</NavigationLink>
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
  const trimmedTitle = chat.title.trim();
  const showAgentBadge = editingTitle || (trimmedTitle !== "" && trimmedTitle !== agentLabel);
  const canManageChat = chat.ownerUserId === me.user.id || workspace.role !== "member";

  return (
    <section className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="grid shrink-0 gap-2 border-b border-divider bg-surface px-4 py-3 md:px-6">
        {backLink}
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex min-w-0 flex-1 items-start gap-3">
            <Avatar name={agentLabel} kind="agent" size="md" className="mt-0.5"
              avatar={agent?.avatar} seed={agent?.id ?? chat.agentId} isChiefOfStaff={agent?.isChiefOfStaff}
              badge={headerDotTone ? <StatusDot tone={headerDotTone} /> : undefined} />
            <div className="grid min-w-0 flex-1 gap-1.5">
              {editingTitle && canManageChat ? (
                <form
                  className="flex flex-wrap items-start gap-2"
                  onSubmit={event => {
                    event.preventDefault();
                    submitTitle();
                  }}
                >
                  <div className="min-w-48 flex-1">
                    <Input
                      aria-label={t("chatTitleLabel")}
                      value={titleDraft}
                      disabled={updateChat.isPending}
                      aria-invalid={titleError ? true : undefined}
                      onChange={event => {
                        setTitleDraft(event.target.value);
                        if (titleError) setTitleError(undefined);
                      }}
                    />
                    {(titleError || updateChat.isError) && (
                      <p role="alert" className="mt-1 text-caption text-error">
                        {titleError ?? chatErrorMessage(updateChat.error)}
                      </p>
                    )}
                  </div>
                  <Button type="submit" loading={updateChat.isPending}>{t("save")}</Button>
                  <Button
                    variant="ghost"
                    disabled={updateChat.isPending}
                    onClick={() => {
                      setEditingTitle(false);
                      setTitleError(undefined);
                      updateChat.reset();
                    }}
                  >
                    {t("cancel")}
                  </Button>
                </form>
              ) : (
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <h2 className="text-heading font-semibold tracking-tight wrap-anywhere">
                    {chat.title.trim() || agentLabel}
                  </h2>
                  {chat.visibility === "workspace" && (
                    <Badge tone="info">{t("chatVisibilityWorkspaceBadge")}</Badge>
                  )}
                  {chat.archivedAt && <Badge tone="neutral">{t("chatArchivedBadge")}</Badge>}
                  {canManageChat && (
                    <Button variant="ghost" className="min-h-7 px-2 py-0.5 text-caption" onClick={openTitleEdit}>
                      {t("chatRename")}
                    </Button>
                  )}
                </div>
              )}

              <div className="flex flex-wrap items-center gap-1.5 text-caption">
                {showAgentBadge && <Badge tone="info">{agentLabel}</Badge>}
                {runtime && <RuntimeCLIBadge cliKind={runtime.cliKind} version={runtime.cliVersion} />}
                {agent && (
                  <Badge tone="neutral">{agent.model ? t("chatModelBadge", { model: agent.model }) : t("chatModelDefault")}</Badge>
                )}
                {/* Trust boundary: always name the machine and owner that will see the plaintext. */}
                {executor.status === "ready" && <Badge tone="neutral">{executor.badgeText}</Badge>}
                {executor.status === "ready" && executor.runtimeOnline !== null && (
                  <RuntimeStatus online={executor.runtimeOnline} />
                )}
                {agent && workspace.role !== "member" && (
                  <NavigationLink
                    variant="title"
                    className="text-caption text-action"
                    href={paths.agent(workspace.slug, agent.id)}
                  >
                    {t("chatSwitchRuntime")}
                  </NavigationLink>
                )}
              </div>
            </div>
          </div>

          {(detail.messages.length > 0 || canManageChat) && (
            <div className="flex flex-wrap items-center gap-1.5">
              {detail.messages.length > 0 && (
                <Button
                  variant="secondary"
                  className="min-h-8 px-2.5 py-1 text-caption"
                  onClick={() => setSynthesisOpen(true)}
                >
                  {t("chatSynthesisOpen")}
                </Button>
              )}
              {canManageChat && (
                <>
                  {!chat.archivedAt && (
                    <Button
                      variant="ghost"
                      className="min-h-8 px-2.5 py-1 text-caption"
                      loading={updateChat.isPending && !editingTitle}
                      onClick={() => updateChat.mutate({
                        id: chat.id,
                        input: { visibility: chat.visibility === "workspace" ? "private" : "workspace" },
                      })}
                    >
                      {t(chat.visibility === "workspace" ? "chatMakePrivate" : "chatMakeWorkspace")}
                    </Button>
                  )}
                  {chat.archivedAt ? (
                    <Button
                      variant="ghost"
                      className="min-h-8 px-2.5 py-1 text-caption"
                      loading={restoreChat.isPending}
                      onClick={() => restoreChat.mutate(chat.id)}
                    >
                      {t("chatRestore")}
                    </Button>
                  ) : (
                    <Button
                      variant="ghost"
                      className="min-h-8 px-2.5 py-1 text-caption"
                      loading={archiveChat.isPending}
                      onClick={() => archiveChat.mutate(chat.id)}
                    >
                      {t("chatArchive")}
                    </Button>
                  )}
                  <Button
                    variant="ghost"
                    className="min-h-8 px-2.5 py-1 text-caption text-danger-ink hover:bg-danger-surface"
                    onClick={() => {
                      deleteChat.reset();
                      setConfirmingDelete(true);
                    }}
                  >
                    {t("chatDelete")}
                  </Button>
                </>
              )}
            </div>
          )}
        </div>
        {headerError && <Callout tone="warning" role="alert">{headerError}</Callout>}
        <ChatConversationAlerts conversation={conversation} />
        <LoadFeedback queries={[chatQuery, ...[agentsQuery, runtimesQuery, membersQuery].filter(query => query.isError)]} />
      </header>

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
