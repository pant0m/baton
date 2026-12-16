import { useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  adoptDocDetail,
  canChangeDocVisibility,
  canDeleteDocResource,
  readDocDrafts,
  removeDocDraft,
  writeDocDrafts,
  getDocAncestors,
  parseDocRevisionConflict,
  paths,
  useDeleteDocMutation,
  useDocComments,
  useDocRecoveredDraft,
  useDocRecoveredDrafts,
  useSetDocVisibilityMutation,
  useUpdateDocMutation,
  type DocDetail,
  type DocFolder,
  type DocSummary,
  type Member,
  type Agent,
} from "@baton/core";
import { authorColor } from "@baton/editor";
import { Avatar, Badge, Button, Callout, Checkbox, ConfirmDialog, CopyButton, LockIcon, popoverEnterClassName, useCopy } from "@baton/ui";
import { useEffect, useId, useReducer, useRef, useState } from "react";
import { formatDateTimeShort, formatRelativeTime, t } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useOptionalCreateIssue } from "../shared/create-issue-context";
import { errorMessage } from "../shared/error-message";
import { buildIssueDraftFromDocSnippet } from "./doc-issue-draft";
import { DocMoveDialog } from "./doc-move-dialog";
import { registerDocSessionPurge } from "./doc-session-registry";
import { DocTitleInput } from "./doc-title-input";
import { DocInspectorPane, type DocInspectorTab } from "./doc-inspector-pane";
import { DocOutlineToggle } from "./doc-outline-toggle";
import { DocumentConflict, DocumentSession } from "./document-session";
import type { SelectionAnchor } from "./body-decorations";
import { RichBody, type BodyInfo, type RichBodyHandle } from "./rich-body";

// A navigation during the debounce or a conflict must not discard a draft.
import type { Presence } from "./live-binding";

function LiveRecoveredDrafts({
  docId,
  closed,
  onDismiss,
}: {
  docId: string;
  closed: NonNullable<DocumentSession<DocDetail>["closedLive"]>;
  onDismiss: () => void;
}) {
  const api = useApi();
  const ws = useWorkspace();
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const draftsQuery = useDocRecoveredDrafts(api, ws.id, docId, { seq: closed.seq });
  const draftQuery = useDocRecoveredDraft(api, ws.id, docId, selectedId);
  const items = draftsQuery.data ?? [];

  return (
    <Callout tone="warning">
      <div className="grid gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <strong>{t("docLiveClosedHeading")}</strong>
        <Button size="sm" variant="ghost" onClick={onDismiss}>
          {t("close")}
        </Button>
      </div>
      <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-control border border-divider bg-canvas p-2 font-mono text-caption">
        {closed.content}
      </pre>
      <div>
        <CopyButton
          size="sm"
          variant="secondary"
          value={closed.content}
          copyLabel={t("docCopyLocalDraft")}
          copiedLabel={t("copied")}
          failedLabel={t("copyError")}
        />
      </div>
      <div className="grid gap-1 border-t border-divider pt-2">
        <strong className="text-caption">{t("docRecoveredDraftsHeading")}</strong>
        {items.length > 0 ? (
          <ul className="grid gap-2">
            {items.map((item) => (
              <li key={item.id} className="grid gap-1">
                <div className="flex flex-wrap items-center gap-2 text-caption">
                  {item.updatedAt && (
                    <span>{formatDateTimeShort(item.updatedAt)}</span>
                  )}
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() =>
                      setSelectedId(selectedId === item.id ? null : item.id)
                    }
                  >
                    {t("docOpenRecoveredDraft")}
                  </Button>
                </div>
                {selectedId === item.id && draftQuery.data !== undefined && (
                  <div className="grid gap-1">
                    <pre className="max-h-52 overflow-auto whitespace-pre-wrap rounded-control border border-divider bg-canvas p-2 font-mono text-caption">
                      {draftQuery.data}
                    </pre>
                    <div>
                      <CopyButton
                        size="sm"
                        variant="secondary"
                        value={draftQuery.data}
                        copyLabel={t("docCopyRecoveredDraft")}
                        copiedLabel={t("copied")}
                        failedLabel={t("copyError")}
                      />
                    </div>
                  </div>
                )}
              </li>
            ))}
          </ul>
        ) : (
          draftsQuery.isSuccess && (
            <p className="text-caption text-muted">
              {t("docRecoveredDraftsEmpty")}
            </p>
          )
        )}
      </div>
      </div>
    </Callout>
  );
}

const sessions = new Map<string, DocumentSession<DocDetail>>();
function guardUnsaved(event: BeforeUnloadEvent) {
  if ([...sessions.values()].some(s => s.livePending || s.hasUnsaved)) {
    event.preventDefault();
    event.returnValue = "";
  }
}
function getFolderChain(
  folders: readonly DocFolder[] | undefined,
  folderId: string | null | undefined,
): DocFolder[] {
  if (!folders?.length || !folderId) return [];
  const byId = new Map(folders.map((folder) => [folder.id, folder]));
  const chain: DocFolder[] = [];
  const seen = new Set<string>();
  let cursor: string | null = folderId;
  while (cursor && !seen.has(cursor)) {
    seen.add(cursor);
    const current = byId.get(cursor);
    if (!current) break;
    chain.push(current);
    cursor = current.parentId;
  }
  return chain.reverse();
}

export default function DocumentWorkspace({
  doc,
  allDocs,
  folders,
  slug,
  threadId,
  members,
  membersTruncated,
  agents,
  autoFocusTitle,
  onTitleAutoFocused,
  onAccessCheck,
  onDeletedDoc,
}: {
  doc: DocDetail;
  allDocs: readonly DocSummary[];
  folders?: readonly DocFolder[];
  slug: string;
  threadId: string | null;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents: readonly Agent[];
  autoFocusTitle?: boolean;
  onTitleAutoFocused?: () => void;
  onAccessCheck: () => void;
  onDeletedDoc: () => void;
}) {
  const bodyHandle = useRef<RichBodyHandle>(null);
  const titleInputRef = useRef<HTMLTextAreaElement>(null);
  const commentsButton = useRef<HTMLButtonElement>(null);
  const inspectorId = useId();
  const api = useApi();
  const ws = useWorkspace();
  const { push } = useNavigation();
  const cache = useQueryClient();
  const desktop = useDesktopState(useDesktopBridge());
  const shareOrigin = desktop?.serverUrl || globalThis.location?.origin || "";
  const user = useAuth().me.user;
  const update = useUpdateDocMutation(api, ws.id);
  const remove = useDeleteDocMutation(api, ws.id);
  const setVisibility = useSetDocVisibilityMutation(api, ws.id);
  const openCreateIssue = useOptionalCreateIssue();
  const comments = useDocComments(api, ws.id, doc.id).data?.comments;
  const [, render] = useReducer((n) => n + 1, 0);
  const key = [ws.id, user.id, doc.id].join("/");
  const [session] = useState<DocumentSession<DocDetail>>(
    () => {
      const previous = sessions.get(key);
      if (previous) return previous;
      const created = new DocumentSession(
        doc,
        async (base, draft) => {
          if (!draft.title.trim()) throw new Error(t("docTitleRequired"));
          try {
            const saved = await api.updateDoc(
              doc.id,
              {
                expectedRevision: base.revision,
                ...(draft.title.trim() !== base.title
                  ? { title: draft.title.trim() }
                  : {}),
                ...(!session.liveBody && draft.content !== base.content
                  ? { content: draft.content }
                  : {}),
              },
              { workspaceId: ws.id },
            );
            adoptDocDetail(cache, ws.id, saved);
            return saved;
          } catch (err) {
            if (err instanceof ApiError && [401, 403, 404].includes(err.status)) {
              onAccessCheck();
            }
            const conflict = parseDocRevisionConflict(err);
            if (conflict)
              throw new DocumentConflict(
                conflict.currentDoc ??
                  (await api.getDoc(doc.id, { workspaceId: ws.id })),
              );
            throw err;
          }
        },
        render,
      );
      try {
        created.restored = readDocDrafts(localStorage, key);
        created.retained = [...created.restored];
      } catch {
        created.storageFailed = true;
      }
      return created;
    },
  );
  useEffect(() => {
    let mounted = true;
    const sync = () => {
      try {
        for (const old of session.restored) {
          if (!session.retained.includes(old)) removeDocDraft(localStorage, key, old);
        }
        session.restored = session.restored.filter(d => session.retained.includes(d));
        writeDocDrafts(localStorage, key, session.storageId, session.draftsToKeep());
        session.storageFailed = false;
      } catch {
        session.storageFailed = true;
      }
      if (mounted) render();
      else if (session.hasUnsaved) {
        sessions.set(key, session);
        window.addEventListener("beforeunload", guardUnsaved);
      } else if (sessions.get(key) === session) sessions.delete(key);
      if (!sessions.size) window.removeEventListener("beforeunload", guardUnsaved);
    };
    sessions.set(key, session);
    const unregisterPurge = registerDocSessionPurge(key, () => {
      session.discardAll();
      if (sessions.get(key) === session) sessions.delete(key);
      if (!sessions.size) window.removeEventListener("beforeunload", guardUnsaved);
    });
    session.subscribe(sync);
    session.resume();
    window.addEventListener("beforeunload", guardUnsaved);
    sync();
    return () => {
      mounted = false;
      unregisterPurge();
      session.suspend();
      sync();
    };
  }, [session, key]);
  useEffect(() => session.remote(doc), [doc, session]);
  const isArchived = Boolean(doc.archivedAt);
  const isPrivate = doc.visibility === "private";
  const guest = useIsGuest();
  const canDelete = canDeleteDocResource(doc, user.id, ws.role, agents);
  const canChangeVisibility = canChangeDocVisibility(doc, user.id, ws.role);
  const hasSubdocs = allDocs.some((item) => item.parentId === doc.id);
  const canCreateIssueFromDoc = Boolean(openCreateIssue) && (!guest || Boolean(doc.projectId));
  // Moving documents between folders is for workspace documents edited by members.
  const canMove = !guest && !isPrivate;
  useEffect(() => {
    if (isArchived) session.suspend();
    else session.resume();
  }, [isArchived, session]);
  useEffect(() => {
    if (!autoFocusTitle || isArchived) return;
    const input = titleInputRef.current;
    if (!input) return;
    input.focus();
    input.select();
    onTitleAutoFocused?.();
  }, [autoFocusTitle, isArchived, onTitleAutoFocused]);
  const [presence, setPresence] = useState<Presence>({
    mode: "solo",
    visitors: [],
  });
  const [tab, setTab] = useState<DocInspectorTab>(
    threadId ? "comments" : "outline",
  );
  const [thread, setThread] = useState(threadId ? { id: threadId } : undefined);
  useEffect(() => {
    if (threadId) {
      setThread({ id: threadId });
      setTab("comments");
    }
  }, [threadId]);
  const [info, setInfo] = useState<BodyInfo>({ outline: [] });
  const [quote, setQuote] = useState<SelectionAnchor>();
  const [menu, setMenu] = useState(false);
  const moreButtonRef = useRef<HTMLButtonElement>(null);
  const menuPanelRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!menu) return;
    function onPointerDown(event: PointerEvent) {
      if (
        event.target instanceof Node &&
        !menuPanelRef.current?.contains(event.target) &&
        !moreButtonRef.current?.contains(event.target)
      ) {
        setMenu(false);
      }
    }
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        setMenu(false);
        moreButtonRef.current?.focus();
      }
    }
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [menu]);
  const [move, setMove] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const docRef = useRef(doc);
  docRef.current = doc;
  const [visibilityConfirm, setVisibilityConfirm] = useState<{
    action: "publish" | "private";
    baselineVisibility: "workspace" | "private";
    baselineProjectId: string | null;
    baselineFolderId: string | null;
  } | null>(null);
  const [visibilitySyncError, setVisibilitySyncError] = useState<string>();
  const [visibilityScopeConflict, setVisibilityScopeConflict] = useState(false);
  const [syncingBeforeVisibility, setSyncingBeforeVisibility] = useState(false);
  function openVisibilityConfirm(nextAction: "publish" | "private") {
    const current = docRef.current;
    setVisibility.reset();
    setVisibilitySyncError(undefined);
    setVisibilityScopeConflict(false);
    setVisibilityConfirm({
      action: nextAction,
      baselineVisibility: current.visibility,
      baselineProjectId: current.projectId ?? null,
      baselineFolderId: current.folderId ?? null,
    });
  }
  const authorsKey = "baton.doc.authors." + user.id;
  const [authors, setAuthors] = useState(
    () => globalThis.localStorage?.getItem(authorsKey) !== "off",
  );
  const { copy, status: copyStatus } = useCopy();
  const updated = session.base;
  const updatedAvatar =
    updated.updatedByType === "agent"
      ? agents.find((a) => a.id === updated.updatedById)?.avatar
      : members.find((m) => m.userId === updated.updatedById)?.avatar;
  const visibleVisitors = presence.visitors.slice(0, 5);
  const overflowVisitors = Math.max(0, presence.visitors.length - visibleVisitors.length);
  const isLiveConnected = session.limitedBodyBytes === undefined && presence.mode === "live";
  const name = (d: DocDetail) =>
    actorLabel(
      { type: d.updatedByType, id: d.updatedById },
      members,
      membersTruncated,
      agents,
    );
  const panel = tab !== "outline" || info.outline.length >= 3;
  const docAncestors = isPrivate ? [] : getDocAncestors(allDocs, doc.id);
  const folderAncestors = isPrivate ? [] : getFolderChain(folders, docAncestors[0]?.folderId ?? doc.folderId);
  function action(fn: () => void) {
    setMenu(false);
    fn();
  }
  function startDiscussion(anchor?: SelectionAnchor) {
    setThread(undefined);
    setQuote(anchor ?? { anchorQuote: "", anchorPrefix: "", anchorSuffix: "" });
    setTab("comments");
  }
  function closeInspector() {
    setQuote(undefined);
    setThread(undefined);
    setTab("outline");
    if (tab === "comments") commentsButton.current?.focus();
  }
  return (
    <section className="min-w-0 rounded-panel border border-divider bg-surface px-4 py-3 sm:px-6">
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-divider pb-3 text-caption">
        <nav className="flex min-w-0 items-center gap-2 text-muted">
          <NavigationLink href={paths.docs(slug)}>
            {t("navDocs")}
          </NavigationLink>
          {folderAncestors.map((folder) => (
            <span key={folder.id} className="inline-flex min-w-0 items-center gap-1">
              <span aria-hidden="true">›</span>
              <span className="max-w-48 truncate">{folder.name}</span>
            </span>
          ))}
          {docAncestors.map((a) => (
            <span key={a.id} className="inline-flex min-w-0 items-center gap-1">
              <span aria-hidden="true">›</span>
              <NavigationLink href={paths.doc(slug, a.id)} className="max-w-48 truncate">
                {a.title}
              </NavigationLink>
            </span>
          ))}
          <span className="truncate">› {updated.title}</span>
          {isPrivate && (
            <Badge tone="neutral">
              <LockIcon className="size-3 shrink-0" />
              {t("docPrivateBadge")}
            </Badge>
          )}
        </nav>
        <div className="relative flex items-center gap-2">
          {isPrivate && !isArchived && canChangeVisibility && (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => openVisibilityConfirm("publish")}
            >
              {t("docPublishAction")}
            </Button>
          )}
          {presence.mode !== "solo" &&
            visibleVisitors.map((visitor) => (
              <span
                key={visitor.id}
                title={visitor.name}
                data-visitor={visitor.id}
                className="inline-flex rounded-full"
                style={{ boxShadow: `0 0 0 2px ${authorColor(visitor.id)}` }}
              >
                <Avatar
                  kind={visitor.type}
                  seed={visitor.id}
                  name={visitor.name}
                  avatar={visitor.avatar}
                  size="xs"
                />
              </span>
            ))}
          {presence.mode !== "solo" && overflowVisitors > 0 && (
            <span
              data-visitors-more={overflowVisitors}
              title={presence.visitors.slice(5).map((visitor) => visitor.name).join(", ")}
              className="inline-flex size-5 items-center justify-center rounded-full bg-surface-subtle text-dense font-medium tabular-nums text-muted"
            >
              +{overflowVisitors}
            </span>
          )}
          <span role="status" className="inline-flex items-center gap-1.5 text-muted transition-opacity duration-(--duration-micro)">
            {isLiveConnected && (
              <span aria-hidden="true" className="size-1.5 rounded-full bg-online" />
            )}
            {t(
              session.limitedBodyBytes !== undefined
                ? "docTooLarge"
                : presence.mode === "live"
                  ? "docLive"
                  : presence.mode === "reconnecting"
                    ? "docReconnecting"
                    : session.rejectedLive &&
                        session.draft.content !== session.base.content
                      ? "docUnsaved"
                      : session.status === "saved"
                        ? session.retained.length ? "docLocalDraftRetained" : "docSaved"
                        : session.status === "saving"
                          ? "docSaving"
                          : "docUnsaved",
            )}
          </span>
          <DocOutlineToggle
            docId={doc.id}
            content={session.draft.content}
            headings={info.outline}
          />
          <Button
            ref={commentsButton}
            size="sm"
            variant="ghost"
            aria-expanded={tab === "comments"}
            aria-controls={tab === "comments" ? inspectorId : undefined}
            onClick={() => {
              if (tab === "comments") closeInspector();
              else setTab("comments");
            }}
          >
            {t("docTabComments")}{" "}
            <span className="tabular-nums">{comments?.filter((c) => !c.parentId && !c.resolvedAt).length ?? 0}</span>
          </Button>
          <Button
            ref={moreButtonRef}
            size="sm"
            variant="ghost"
            aria-label={t("moreActions")}
            aria-expanded={menu}
            onClick={() => setMenu(!menu)}
          >
            ⋯
          </Button>
          {menu && (
            <div
              ref={menuPanelRef}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  const controls = Array.from(menuPanelRef.current?.querySelectorAll<HTMLElement>("button:not(:disabled), input:not(:disabled)") ?? []);
                  if (!controls.length) return;
                  e.preventDefault();
                  const idx = controls.indexOf(e.target as HTMLElement);
                  const step = e.key === "ArrowDown" ? 1 : -1;
                  const next = idx < 0 ? (step > 0 ? 0 : controls.length - 1) : (idx + step + controls.length) % controls.length;
                  controls[next]?.focus();
                }
              }}
              className={`absolute right-0 top-full z-20 mt-1 grid min-w-44 gap-px rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-right" })}`}
            >
              <Button
                size="sm"
                variant="ghost"
                className="justify-start!"
                onClick={() =>
                  void copy(new URL(paths.doc(slug, doc.id), shareOrigin).href)
                }
              >
                {t(copyStatus === "copied" ? "copied" : "docCopyLink")}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                className="justify-start!"
                onClick={() => action(() => push(`${paths.doc(slug, doc.id)}/history`))}
              >
                {t("docTabHistory")}
              </Button>
              {!isArchived && canMove && (
                <Button
                  size="sm"
                  variant="ghost"
                  className="justify-start!"
                  onClick={() => action(() => setMove(true))}
                >
                  {t("docMoveAction")}
                </Button>
              )}
              {!isArchived && canChangeVisibility && (
                isPrivate ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    className="justify-start!"
                    onClick={() => action(() => openVisibilityConfirm("publish"))}
                  >
                    {t("docPublishAction")}
                  </Button>
                ) : (
                  <Button
                    size="sm"
                    variant="ghost"
                    className="justify-start!"
                    disabled={hasSubdocs}
                    title={hasSubdocs ? t("docMakePrivateHasSubdocsHint") : undefined}
                    onClick={() => action(() => openVisibilityConfirm("private"))}
                  >
                    {t("docMakePrivateAction")}
                  </Button>
                )
              )}
              <Button
                size="sm"
                variant="ghost"
                className="justify-start!"
                onClick={() =>
                  action(() =>
                    update.mutate({
                      id: doc.id,
                      input: {
                        expectedRevision: doc.revision,
                        archived: !isArchived,
                      },
                    }),
                  )
                }
              >
                {t(
                  isArchived ? "docRestoreAction" : "docArchiveAction",
                )}
              </Button>
              {canDelete && (
                <>
                  <div role="separator" className="my-1 border-t border-divider" />
                  <Button
                    size="sm"
                    variant="ghost"
                    className="justify-start! text-danger-ink! hover:bg-danger-surface!"
                    onClick={() => action(() => setDeleting(true))}
                  >
                    {t("delete")}
                  </Button>
                </>
              )}
              <label className="mt-1 flex cursor-pointer items-center gap-2 border-t border-divider px-2.5 pt-2 pb-1.5 text-control text-ink">
                <Checkbox
                  checked={authors}
                  onChange={(e) => {
                    setAuthors(e.target.checked);
                    localStorage.setItem(
                      authorsKey,
                      e.target.checked ? "on" : "off",
                    );
                  }}
                />
                {t("docShowAuthors")}
              </label>
            </div>
          )}
        </div>
      </header>
      <div
        className={panel ? `grid gap-4 ${tab === "comments" ? "xl:grid-cols-[minmax(0,1fr)_20rem]" : "xl:grid-cols-[minmax(0,1fr)_17rem]"}` : ""}
      >
        <article className="min-w-0 py-5 pl-3 sm:pl-12 md:pl-14">
          {visibilityScopeConflict && (
            <Callout tone="warning" role="alert">
              <p>{t("docConflictBody")}</p>
            </Callout>
          )}
          {session.status === "conflict" && session.latest && (
            <Callout tone="warning" role="alert">
              <strong>
                {t("docConflictAuthor", { actor: name(session.latest) })}
              </strong>
              <p>{t("docConflictBody")}</p>
              <Button size="sm" onClick={() => session.loadLatest()}>
                {t("docConflictReloadLatest")}
              </Button>
            </Callout>
          )}
          {session.closedLive && (
            <LiveRecoveredDrafts
              docId={doc.id}
              closed={session.closedLive}
              onDismiss={() => session.dismissLiveClose()}
            />
          )}
          {session.storageFailed && <Callout tone="warning" role="alert">{t("docDraftStorageFailed")}</Callout>}
          {session.retained.map((draft, i) => (
            <details open key={i}>
              <summary>
                {t("docConflictRetainedDraft", { revision: draft.revision })}
              </summary>
              <p>{draft.title}</p>
              <pre className="max-h-52 overflow-auto whitespace-pre-wrap">
                {draft.content}
              </pre>
              <div className="flex flex-wrap gap-2">
                <Button size="sm" disabled={isArchived} onClick={() => bodyHandle.current?.restoreDraft(i)}>{t("restoreLocalDraft")}</Button>
                <CopyButton value={[draft.title, draft.content].filter(Boolean).join("\n\n")} copyLabel={t("copyLocalDraft")}
                  copiedLabel={t("copied")} failedLabel={t("copyError")} />
                <Button size="sm" variant="ghost" onClick={() => session.discardRetained(i)}>{t("docDiscardDraft")}</Button>
              </div>
            </details>
          ))}
          {session.status === "error" && (
            <Callout role="alert" tone="warning">
              {errorMessage(session.error)}{" "}
              <Button size="sm" onClick={() => void session.flush()}>
                {t("retry")}
              </Button>
            </Callout>
          )}
          {update.isError && update.variables?.input.archived !== undefined && (
            <Callout role="alert" tone="warning">
              {errorMessage(update.error)}
            </Callout>
          )}
          <div className="flex flex-wrap items-start gap-2.5">
            <DocTitleInput
              inputRef={titleInputRef}
              ariaLabel={t("docTitleLabel")}
              placeholder={t("docTitlePlaceholder")}
              readOnly={isArchived}
              value={session.draft.title}
              onCompositionStart={() => {
                if (!isArchived) session.compose(true);
              }}
              onCompositionEnd={() => {
                if (!isArchived) session.compose(false);
              }}
              onChange={(nextTitle) => {
                if (!isArchived) session.edit({ title: nextTitle });
              }}
              onEnter={() => {
                if (!isArchived) bodyHandle.current?.focus();
              }}
            />
            {isArchived && (
              <>
                <Badge tone="neutral">{t("archived")}</Badge>
                <Button
                  size="sm"
                  variant="secondary"
                  loading={update.isPending}
                  onClick={() =>
                    update.mutate({
                      id: doc.id,
                      input: {
                        expectedRevision: doc.revision,
                        archived: false,
                      },
                    })
                  }
                >
                  {t("docRestoreAction")}
                </Button>
              </>
            )}
          </div>
          <button
            type="button"
            title={formatDateTimeShort(updated.updatedAt)}
            className="mt-1 mb-6 inline-flex cursor-pointer items-center gap-1.5 text-caption text-muted hover:text-ink"
            onClick={() => {
              setQuote(undefined);
              setTab(tab === "history" ? "outline" : "history");
            }}
          >
            <span aria-hidden="true" className="inline-flex shrink-0">
              <Avatar
                kind={updated.updatedByType === "agent" ? "agent" : "member"}
                seed={updated.updatedById}
                name={name(updated)}
                avatar={updatedAvatar}
                size="xs"
              />
            </span>
            {t("docUpdatedMeta", {
              actor: name(updated),
              time: formatRelativeTime(updated.updatedAt),
            })}
          </button>
          <RichBody
            ref={bodyHandle}
            readOnly={isArchived}
            onPresence={setPresence}
            onAccessCheck={onAccessCheck}
            session={session}
            shareOrigin={shareOrigin}
            authors={authors}
            members={members}
            agents={agents}
            userId={user.id}
            comments={comments}
            activeThreadId={thread?.id}
            draftAnchor={quote}
            onInfo={setInfo}
            onComment={startDiscussion}
            onCreateIssue={
              canCreateIssueFromDoc
                ? (snippet) => {
                    const draft = buildIssueDraftFromDocSnippet(snippet, doc);
                    if (draft) openCreateIssue?.(draft);
                  }
                : undefined
            }
            onThread={(id) => {
              setThread({ id });
              setTab("comments");
            }}
            onClearThread={() => setThread(undefined)}
          />
        </article>
        {panel && (
          <div
            onKeyDown={event => {
              if (tab !== "outline" && event.key === "Escape" && !event.defaultPrevented && !event.nativeEvent.isComposing) {
                if (
                  event.target instanceof Element &&
                  event.target.closest('dialog, [role="menu"], [role="listbox"], input, textarea, select, [contenteditable="true"]')
                ) {
                  return;
                }
                event.preventDefault();
                closeInspector();
              }
            }}
            className={
              tab === "outline"
                ? "hidden xl:sticky xl:top-3 xl:block xl:max-h-[calc(100dvh-1.5rem-var(--shell-bottom-inset,0px))] xl:self-start"
                : "fixed top-0 right-0 bottom-[var(--shell-bottom-inset,0px)] z-30 w-80 max-w-full overflow-auto border-l border-divider bg-surface p-2 shadow-(--shadow-popover) max-xl:transition-transform max-xl:duration-(--duration-sheet) max-xl:ease-(--ease-sheet) max-xl:starting:translate-x-full motion-reduce:transition-none xl:sticky xl:inset-auto xl:top-3 xl:z-auto xl:flex xl:max-h-[calc(100dvh-1.5rem-var(--shell-bottom-inset,0px))] xl:w-auto xl:flex-col xl:self-start xl:border-0 xl:p-0 xl:shadow-none"
            }
          >
            {tab !== "outline" && (
              <div className="flex justify-end">
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={closeInspector}
                >
                  {t("close")}
                </Button>
              </div>
            )}
            <DocInspectorPane
              id={inspectorId}
              doc={{ ...updated, archivedAt: doc.archivedAt, revision: Math.max(updated.revision, doc.revision) }}
              attached={info.attached}
              edited={info.edited}
              outline={info.outline}
              slug={slug}
              members={members}
              membersTruncated={membersTruncated}
              agents={agents}
              thread={thread}
              draft={quote}
              activeTab={tab}
              onSelectThread={(id) => setThread(id ? { id } : undefined)}
              onStartDraft={() => startDiscussion()}
              onEndDraft={id => {
                setQuote(undefined);
                if (id) setThread({ id });
                else commentsButton.current?.focus();
              }}
            />
          </div>
        )}
      </div>
      {move && (
        <DocMoveDialog
          target={{ kind: "doc", doc }}
          folders={folders ?? []}
          allDocs={allDocs}
          onClose={() => setMove(false)}
        />
      )}
      {deleting && (
        <ConfirmDialog
          title={t("docDeleteConfirmTitle")}
          cancelLabel={t("cancel")}
          danger
          pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error) : undefined}
          onClose={() => setDeleting(false)}
          onConfirm={() => {
            void remove.mutateAsync(doc.id).then(onDeletedDoc).catch(() => undefined);
          }}
        >
          {t("docDeleteConfirmBody", { title: updated.title })}
        </ConfirmDialog>
      )}
      {visibilityConfirm && (
        <ConfirmDialog
          title={t(visibilityConfirm.action === "publish" ? "docPublishConfirmTitle" : "docMakePrivateConfirmTitle")}
          confirmLabel={t(visibilityConfirm.action === "publish" ? "docPublishConfirmSubmit" : "docMakePrivateConfirmTitle")}
          cancelLabel={t("cancel")}
          pending={syncingBeforeVisibility || setVisibility.isPending}
          error={visibilitySyncError ?? (setVisibility.isError ? errorMessage(setVisibility.error) : undefined)}
          onClose={() => {
            setVisibilitySyncError(undefined);
            setVisibilityConfirm(null);
          }}
          onConfirm={() => {
            const frozen = visibilityConfirm;
            const targetVisibility = frozen.action === "publish" ? "workspace" : "private";
            const matchesFrozenBaseline = (
              candidate: Pick<DocDetail, "visibility" | "projectId" | "folderId">,
            ) =>
              candidate.visibility === frozen.baselineVisibility &&
              (candidate.projectId ?? null) === frozen.baselineProjectId &&
              (candidate.folderId ?? null) === frozen.baselineFolderId;
            const invalidateStaleConfirm = () => {
              setVisibilitySyncError(undefined);
              setVisibilityConfirm(null);
              setVisibilityScopeConflict(true);
            };
            if (!matchesFrozenBaseline(docRef.current) || !matchesFrozenBaseline(session.base)) {
              invalidateStaleConfirm();
              return;
            }
            setVisibilitySyncError(undefined);
            setSyncingBeforeVisibility(true);
            void (async () => {
              try {
                const wasLive = session.liveBody || session.livePending;
                if (wasLive) {
                  const outboundAcked =
                    (await bodyHandle.current?.drainLive()) ?? !session.livePending;
                  if (!outboundAcked) {
                    setVisibilitySyncError(t("docUnsaved"));
                    return;
                  }
                }
                const synced = await session.ensureSynced();
                if (!synced.ok) {
                  if (synced.reason === "conflict") {
                    setVisibilityConfirm(null);
                    return;
                  }
                  setVisibilitySyncError(
                    synced.reason === "error" && synced.error !== undefined
                      ? errorMessage(synced.error)
                      : t("docUnsaved"),
                  );
                  return;
                }
                if (!matchesFrozenBaseline(docRef.current) || !matchesFrozenBaseline(session.base)) {
                  invalidateStaleConfirm();
                  return;
                }
                let expectedRevision = Math.max(synced.revision, docRef.current.revision);
                if (wasLive) {
                  const latest = await api.getDoc(doc.id, { workspaceId: ws.id });
                  adoptDocDetail(cache, ws.id, latest);
                  session.remote(latest);
                  if (!matchesFrozenBaseline(latest)) {
                    invalidateStaleConfirm();
                    return;
                  }
                  expectedRevision = Math.max(expectedRevision, latest.revision);
                }
                await setVisibility.mutateAsync({
                  id: doc.id,
                  input: {
                    visibility: targetVisibility,
                    expectedRevision,
                  },
                });
                setVisibilityConfirm(null);
              } catch (err) {
                const conflict = parseDocRevisionConflict(err);
                if (conflict?.currentDoc) {
                  adoptDocDetail(cache, ws.id, conflict.currentDoc);
                  session.remote(conflict.currentDoc);
                  if (!matchesFrozenBaseline(conflict.currentDoc)) {
                    invalidateStaleConfirm();
                    return;
                  }
                }
                setVisibilitySyncError(errorMessage(err));
              } finally {
                setSyncingBeforeVisibility(false);
              }
            })();
          }}
        >
          {t(visibilityConfirm.action === "publish" ? "docPublishConfirmBody" : "docMakePrivateConfirmBody")}
        </ConfirmDialog>
      )}
    </section>
  );
}
