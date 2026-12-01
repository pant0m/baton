"use client";

import {
  adoptDocDetail,
  ApiError,
  computeSelectionAnchorContext,
  getDocAncestors,
  membersQueryOptions,
  parseDocRevisionConflict,
  paths,
  projectsQueryOptions,
  useCreateDocCommentMutation,
  useDeleteDocMutation,
  useDoc,
  useDocs,
  useUpdateDocMutation,
  type Agent,
  type DocDetail,
  type DocSummary,
  type Member,
  type ProjectListItem,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  ConfirmDialog,
  EmptyState,
  Field,
  Input,
  PlusIcon,
  Select,
  Textarea,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { Markdown } from "../shared/markdown";
import { CreateDocDialog, MoveDocDialog } from "./doc-dialogs";
import { DocInspectorPane, type DocInspectorTab } from "./doc-inspector-pane";
import { displayDocIcon, DocTreeSidebar } from "./doc-tree-sidebar";

interface ConflictState {
  message: string;
  latestDoc: DocDetail | null;
  inspectingLatest: boolean;
}

function InlineCommentComposer({
  doc,
  agents,
  initialQuote,
  onSubmitted,
  onClose,
}: {
  doc: DocDetail;
  agents: readonly Agent[];
  initialQuote: string;
  onSubmitted: () => void;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createComment = useCreateDocCommentMutation(api, workspace.id);
  const [quote, setQuote] = useState(initialQuote);
  const [mentionAgentId, setMentionAgentId] = useState("");
  const [body, setBody] = useState("");
  const [bodyError, setBodyError] = useState<string>();

  const activeAgents = useMemo(
    () => agents.filter((agent) => agent.archivedAt === null),
    [agents],
  );

  return (
    <section
      role="dialog"
      aria-label={t("docCommentPopoverTitle")}
      className="grid gap-3 rounded-panel border border-action/40 bg-surface-subtle/60 p-4 shadow-(--shadow-card)"
    >
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-control font-semibold text-ink">{t("docCommentPopoverTitle")}</h3>
      </div>

      <form
        className="grid gap-3"
        onSubmit={(event) => {
          event.preventDefault();
          const trimmedBody = body.trim();
          if (!trimmedBody) {
            setBodyError(t("docCommentBodyRequired"));
            return;
          }
          setBodyError(undefined);
          const anchor = computeSelectionAnchorContext(doc.content, quote);
          createComment.mutate(
            {
              docId: doc.id,
              input: {
                body: trimmedBody,
                ...(anchor.anchorQuote
                  ? {
                      anchorQuote: anchor.anchorQuote,
                      anchorPrefix: anchor.anchorPrefix,
                      anchorSuffix: anchor.anchorSuffix,
                    }
                  : {}),
                ...(mentionAgentId ? { mentionAgentId } : {}),
              },
            },
            {
              onSuccess: () => {
                onSubmitted();
              },
            },
          );
        }}
      >
        <Field label={t("docCommentQuoteLabel")}>
          {(control) => (
            <Input
              {...control}
              value={quote}
              placeholder={t("docCommentQuotePlaceholder")}
              onChange={(event) => setQuote(event.currentTarget.value)}
            />
          )}
        </Field>

        <Field label={t("docCommentAgentLabel")}>
          {(control) => (
            <Select
              {...control}
              value={mentionAgentId}
              onChange={(event) => setMentionAgentId(event.currentTarget.value)}
            >
              <option value="">{t("docCommentAgentNone")}</option>
              {activeAgents.map((agent) => (
                <option key={agent.id} value={agent.id}>
                  @{agent.name}
                </option>
              ))}
            </Select>
          )}
        </Field>

        <Field label={t("docCommentBodyLabel")} error={bodyError}>
          {(control) => (
            <Textarea
              {...control}
              autoFocus
              rows={3}
              value={body}
              placeholder={t("docCommentBodyPlaceholder")}
              onChange={(event) => {
                setBody(event.currentTarget.value);
                if (bodyError) setBodyError(undefined);
              }}
            />
          )}
        </Field>

        {createComment.isError && (
          <Callout tone="warning" role="alert">
            {errorMessage(createComment.error)}
          </Callout>
        )}

        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" size="sm" onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" size="sm" loading={createComment.isPending}>
            {t("docCommentSubmit")}
          </Button>
        </div>
      </form>
    </section>
  );
}

function DocCenterWorkspace({
  doc,
  allDocs,
  slug,
  projects,
  members,
  membersTruncated,
  agents,
  onSelectDoc,
  onDeletedDoc,
  onCommentCreated,
  onDraftContentChange,
}: {
  doc: DocDetail;
  allDocs: readonly DocSummary[];
  slug: string;
  projects: readonly ProjectListItem[];
  members: readonly Member[];
  membersTruncated?: boolean;
  agents: readonly Agent[];
  onSelectDoc: (docId: string) => void;
  onDeletedDoc: () => void;
  onCommentCreated: () => void;
  onDraftContentChange: (content: string | undefined) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const queryClient = useQueryClient();
  const squadsQuery = useWorkspaceSquads();
  const updateDoc = useUpdateDocMutation(api, workspace.id);
  const deleteDoc = useDeleteDocMutation(api, workspace.id);

  const articleRef = useRef<HTMLDivElement>(null);

  const [editing, setEditing] = useState(false);
  const [baseRevision, setBaseRevision] = useState(doc.revision);
  const [draftTitle, setDraftTitle] = useState(doc.title);
  const [draftProjectId, setDraftProjectId] = useState(doc.projectId ?? "");
  const [draftContent, setDraftContent] = useState(doc.content);
  const [draftSummary, setDraftSummary] = useState("");
  const [titleError, setTitleError] = useState<string>();
  const [conflict, setConflict] = useState<ConflictState>();
  const [saveError, setSaveError] = useState<string>();

  const [selectedQuote, setSelectedQuote] = useState("");
  const [commentPopoverOpen, setCommentPopoverOpen] = useState(false);
  const [commentInitialQuote, setCommentInitialQuote] = useState("");
  const [moveOpen, setMoveOpen] = useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);

  const ancestors = useMemo(() => getDocAncestors(allDocs, doc.id), [allDocs, doc.id]);
  const linkedProject = useMemo(
    () => projects.find((project) => project.id === doc.projectId),
    [doc.projectId, projects],
  );
  const updatedBy = actorLabel(
    { type: doc.updatedByType, id: doc.updatedById },
    members,
    membersTruncated,
    agents,
  );

  function enterEditMode() {
    setBaseRevision(doc.revision);
    setDraftTitle(doc.title);
    setDraftProjectId(doc.projectId ?? "");
    setDraftContent(doc.content);
    setDraftSummary("");
    setTitleError(undefined);
    setConflict(undefined);
    setSaveError(undefined);
    setEditing(true);
    onDraftContentChange(doc.content);
  }

  function exitEditMode() {
    setEditing(false);
    setConflict(undefined);
    setSaveError(undefined);
    setTitleError(undefined);
    onDraftContentChange(undefined);
  }

  async function submitRevision(expectedRevision: number) {
    const trimmedTitle = draftTitle.trim();
    if (!trimmedTitle) {
      setTitleError(t("docTitleRequired"));
      return;
    }
    setTitleError(undefined);
    setSaveError(undefined);
    try {
      const saved = await updateDoc.mutateAsync({
        id: doc.id,
        input: {
          expectedRevision,
          title: trimmedTitle,
          projectId: draftProjectId || null,
          content: draftContent,
          ...(draftSummary.trim() ? { summary: draftSummary.trim() } : {}),
        },
      });
      setBaseRevision(saved.revision);
      setConflict(undefined);
      setEditing(false);
      onDraftContentChange(undefined);
    } catch (err) {
      const conflictInfo = parseDocRevisionConflict(err);
      if (conflictInfo) {
        let latestDoc = conflictInfo.currentDoc;
        if (!latestDoc) {
          try {
            latestDoc = await api.getDoc(doc.id, { workspaceId: workspace.id });
          } catch {
            latestDoc = null;
          }
        }
        setConflict({
          message: conflictInfo.message,
          latestDoc,
          inspectingLatest: false,
        });
        return;
      }
      setSaveError(errorMessage(err));
    }
  }

  async function inspectLatestOnConflict() {
    if (!conflict) return;
    if (conflict.latestDoc) {
      setConflict((prev) => (prev ? { ...prev, inspectingLatest: !prev.inspectingLatest } : prev));
      return;
    }
    try {
      const fetched = await api.getDoc(doc.id, { workspaceId: workspace.id });
      setConflict((prev) =>
        prev ? { ...prev, latestDoc: fetched, inspectingLatest: true } : prev,
      );
    } catch (err) {
      setSaveError(errorMessage(err));
    }
  }

  async function reloadLatestAndDiscardDraft() {
    let latest = conflict?.latestDoc ?? null;
    if (!latest) {
      try {
        latest = await api.getDoc(doc.id, { workspaceId: workspace.id });
      } catch (err) {
        setSaveError(errorMessage(err));
        return;
      }
    }
    adoptDocDetail(queryClient, workspace.id, latest);
    setBaseRevision(latest.revision);
    setDraftTitle(latest.title);
    setDraftProjectId(latest.projectId ?? "");
    setDraftContent(latest.content);
    setDraftSummary("");
    setConflict(undefined);
    setSaveError(undefined);
    onDraftContentChange(latest.content);
  }

  function handleTextSelection() {
    const selection = typeof window !== "undefined" ? window.getSelection?.() : null;
    if (!selection || selection.isCollapsed) {
      setSelectedQuote("");
      return;
    }
    const anchorNode = selection.anchorNode;
    if (anchorNode && articleRef.current && !articleRef.current.contains(anchorNode)) {
      return;
    }
    const text = selection.toString().trim();
    if (text) {
      setSelectedQuote(text);
      setCommentInitialQuote(text);
      setCommentPopoverOpen(true);
    }
  }

  function toggleArchive() {
    updateDoc.reset();
    updateDoc.mutate({
      id: doc.id,
      input: {
        expectedRevision: doc.revision,
        archived: doc.archivedAt === null,
      },
    });
  }

  return (
    <section className="grid min-w-0 content-start gap-4 rounded-panel border border-divider/80 bg-surface p-5 shadow-(--shadow-card)">
      <header className="grid gap-3 border-b border-divider pb-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-muted">
            <NavigationLink
              href={paths.docs(slug)}
              className="text-muted! hover:text-ink!"
            >
              {t("navDocs")}
            </NavigationLink>
            {ancestors.map((ancestor) => (
              <span key={ancestor.id} className="inline-flex items-center gap-1.5">
                <span aria-hidden="true">/</span>
                <NavigationLink
                  href={paths.doc(slug, ancestor.id)}
                  onClick={() => onSelectDoc(ancestor.id)}
                  className="max-w-40 truncate text-muted! hover:text-ink!"
                >
                  {ancestor.title}
                </NavigationLink>
              </span>
            ))}
            <span aria-hidden="true">/</span>
            <Badge tone="info">{t("docRevisionBadge", { revision: doc.revision })}</Badge>
            {doc.archivedAt && <Badge tone="neutral">{t("docArchivedBadge")}</Badge>}
            {linkedProject && (
              <NavigationLink
                href={paths.project(slug, linkedProject.id)}
                className="rounded-control bg-surface-subtle px-2 py-0.5 text-dense font-medium text-ink no-underline! ring-1 ring-inset ring-divider hover:bg-info-surface"
              >
                {linkedProject.name}
              </NavigationLink>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {!editing && (
              <>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setCommentInitialQuote(selectedQuote);
                    setCommentPopoverOpen(true);
                  }}
                >
                  {t("docAddCommentAction")}
                </Button>
                <Button size="sm" onClick={enterEditMode}>
                  {t("docEditAction")}
                </Button>
              </>
            )}
            <Button variant="ghost" size="sm" onClick={() => setMoveOpen(true)}>
              {t("docMoveAction")}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={updateDoc.isPending}
              onClick={toggleArchive}
            >
              {t(doc.archivedAt ? "docRestoreAction" : "docArchiveAction")}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              className="text-danger-ink! hover:bg-danger-surface!"
              onClick={() => {
                deleteDoc.reset();
                setConfirmDeleteOpen(true);
              }}
            >
              {t("docDeleteAction")}
            </Button>
          </div>
        </div>

        {!editing && (
          <div className="grid gap-1">
            <h1 className="flex items-center gap-2 text-title font-semibold tracking-tight text-ink wrap-anywhere">
              {displayDocIcon(doc.icon) && <span aria-hidden="true">{displayDocIcon(doc.icon)}</span>}
              <span>{doc.title}</span>
            </h1>
            <p className="text-caption text-muted">
              {t("docUpdatedMeta", {
                revision: doc.revision,
                actor: updatedBy,
                time: formatDateTimeShort(doc.updatedAt),
              })}
            </p>
          </div>
        )}
      </header>

      {editing ? (
        <div className="grid min-w-0 gap-4">
          {conflict && (
            <Callout tone="warning" role="alert">
              <div className="grid gap-2.5">
                <p className="font-semibold">
                  {conflict.latestDoc
                    ? t("docConflictTitle", { revision: conflict.latestDoc.revision })
                    : t("docConflictTitleGeneric")}
                </p>
                <p className="text-caption">{t("docConflictBody")}</p>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => { void inspectLatestOnConflict(); }}
                  >
                    {t(conflict.inspectingLatest ? "docConflictHideLatest" : "docConflictInspectLatest")}
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => { void reloadLatestAndDiscardDraft(); }}
                  >
                    {t("docConflictReloadLatest")}
                  </Button>
                  {conflict.latestDoc && (
                    <Button
                      size="sm"
                      loading={updateDoc.isPending}
                      onClick={() => { void submitRevision(conflict.latestDoc!.revision); }}
                    >
                      {t("docConflictOverwriteSave", { next: conflict.latestDoc.revision + 1 })}
                    </Button>
                  )}
                </div>
                {conflict.inspectingLatest && conflict.latestDoc && (
                  <div className="mt-1 grid gap-1 rounded-control border border-divider bg-surface p-3 text-ink">
                    <p className="text-dense font-semibold text-muted">
                      {t("docConflictLatestHeading", { revision: conflict.latestDoc.revision })} · {conflict.latestDoc.title}
                    </p>
                    <pre className="max-h-48 overflow-auto font-mono text-dense whitespace-pre-wrap wrap-anywhere">
                      {conflict.latestDoc.content}
                    </pre>
                  </div>
                )}
              </div>
            </Callout>
          )}

          {saveError && (
            <Callout tone="warning" role="alert">
              {saveError}
            </Callout>
          )}

          <form
            className="grid gap-4"
            onSubmit={(event) => {
              event.preventDefault();
              void submitRevision(baseRevision);
            }}
          >
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("docTitleLabel")} error={titleError}>
                {(control) => (
                  <Input
                    {...control}
                    value={draftTitle}
                    onChange={(event) => {
                      setDraftTitle(event.currentTarget.value);
                      if (titleError) setTitleError(undefined);
                    }}
                  />
                )}
              </Field>
              <Field label={t("docProjectLabel")}>
                {(control) => (
                  <Select
                    {...control}
                    value={draftProjectId}
                    onChange={(event) => setDraftProjectId(event.currentTarget.value)}
                  >
                    <option value="">{t("docProjectNone")}</option>
                    {projects.map((project) => (
                      <option key={project.id} value={project.id}>
                        {project.name}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
            </div>

            <Field label={t("docContentLabel")}>
              {(control) => (
                <Textarea
                  {...control}
                  rows={16}
                  className="font-mono text-caption leading-relaxed"
                  value={draftContent}
                  placeholder={t("docContentPlaceholder")}
                  onChange={(event) => {
                    const next = event.currentTarget.value;
                    setDraftContent(next);
                    onDraftContentChange(next);
                  }}
                />
              )}
            </Field>

            <Field label={t("docSummaryLabel")}>
              {(control) => (
                <Input
                  {...control}
                  value={draftSummary}
                  placeholder={t("docSummaryPlaceholder")}
                  onChange={(event) => setDraftSummary(event.currentTarget.value)}
                />
              )}
            </Field>

            <div className="flex flex-wrap items-center justify-end gap-2">
              <Button variant="ghost" onClick={exitEditMode}>
                {t("cancel")}
              </Button>
              <Button type="submit" loading={updateDoc.isPending}>
                {t("docSaveRevision", { from: baseRevision, to: baseRevision + 1 })}
              </Button>
            </div>
          </form>
        </div>
      ) : (
        <div className="grid min-w-0 gap-4">
          {selectedQuote && !commentPopoverOpen && (
            <div className="flex items-center justify-between gap-2 rounded-control border border-action/35 bg-info-surface/40 px-3 py-2 text-caption">
              <span className="min-w-0 flex-1 truncate italic text-muted">{selectedQuote}</span>
              <Button
                size="sm"
                variant="secondary"
                onClick={() => {
                  setCommentInitialQuote(selectedQuote);
                  setCommentPopoverOpen(true);
                }}
              >
                {t("docAddSelectionCommentAction")}
              </Button>
            </div>
          )}

          {commentPopoverOpen && (
            <InlineCommentComposer
              key={commentInitialQuote}
              doc={doc}
              agents={agents}
              initialQuote={commentInitialQuote}
              onSubmitted={() => {
                setCommentPopoverOpen(false);
                setSelectedQuote("");
                onCommentCreated();
              }}
              onClose={() => setCommentPopoverOpen(false)}
            />
          )}

          <div
            ref={articleRef}
            onMouseUp={handleTextSelection}
            onKeyUp={handleTextSelection}
            className="min-h-64 rounded-control bg-surface py-1"
          >
            <Markdown
              source={doc.content}
              slug={slug}
              members={members}
              membersTruncated={membersTruncated}
              agents={agents}
              squads={squadsQuery.data?.squads}
              projects={projects}
              apiBase={api.baseUrl ?? ""}
              headingIdPrefix="doc-heading-"
            />
          </div>
        </div>
      )}

      {moveOpen && (
        <MoveDocDialog
          doc={doc}
          allDocs={allDocs}
          onClose={() => setMoveOpen(false)}
        />
      )}

      {confirmDeleteOpen && (
        <ConfirmDialog
          title={t("docDeleteConfirmTitle")}
          cancelLabel={t("cancel")}
          pending={deleteDoc.isPending}
          error={deleteDoc.isError ? errorMessage(deleteDoc.error) : undefined}
          onClose={() => setConfirmDeleteOpen(false)}
          onConfirm={() => {
            deleteDoc.mutate(doc.id, {
              onSuccess: () => {
                setConfirmDeleteOpen(false);
                onDeletedDoc();
              },
            });
          }}
        >
          <p className="text-muted">{t("docDeleteConfirmBody", { title: doc.title })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

export function DocsPage({ selectedDocId }: { selectedDocId?: string }) {
  const api = useApi();
  const workspace = useWorkspace();
  const queryClient = useQueryClient();
  const { push } = useNavigation();

  const [projectFilter, setProjectFilter] = useState("");
  const [includeArchived, setIncludeArchived] = useState(false);
  const [localSelectedId, setLocalSelectedId] = useState<string | undefined>(selectedDocId);
  const [inspectorTab, setInspectorTab] = useState<DocInspectorTab>("outline");
  const [draftPreviewContent, setDraftPreviewContent] = useState<string>();
  const [createTarget, setCreateTarget] = useState<{ open: boolean; parent?: DocSummary }>({ open: false });

  useEffect(() => {
    if (selectedDocId !== undefined) {
      setLocalSelectedId(selectedDocId);
    }
  }, [selectedDocId]);

  const docsQuery = useDocs(api, workspace.id, {
    ...(projectFilter ? { projectId: projectFilter } : {}),
    ...(includeArchived ? { includeArchived: true } : {}),
  });
  const allDocsQuery = useDocs(api, workspace.id, { includeArchived: true });
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();

  const visibleDocs = docsQuery.data?.docs ?? [];
  const allDocs = allDocsQuery.data?.docs ?? visibleDocs;
  const projects = projectsQuery.data?.projects ?? [];
  const members = membersQuery.data?.members ?? [];
  const agents = agentsQuery.data?.agents ?? [];

  const effectiveDocId = selectedDocId ?? localSelectedId ?? visibleDocs[0]?.id;

  const detailQuery = useDoc(api, workspace.id, effectiveDocId ?? "", {
    enabled: Boolean(effectiveDocId),
  });
  const detailNotFound = detailQuery.error instanceof ApiError && detailQuery.error.status === 404;

  function navigateToDoc(docId: string) {
    setLocalSelectedId(docId);
    setDraftPreviewContent(undefined);
    push(paths.doc(workspace.slug, docId));
  }

  return (
    <div className="mx-auto grid max-w-[92rem] gap-4 lg:min-h-[calc(100dvh-5.5rem)] lg:grid-cols-[15.5rem_minmax(0,1fr)_19.5rem]">
      <DocTreeSidebar
        slug={workspace.slug}
        docs={visibleDocs}
        projects={projects}
        activeDocId={effectiveDocId}
        projectFilter={projectFilter}
        includeArchived={includeArchived}
        onChangeProjectFilter={setProjectFilter}
        onChangeIncludeArchived={setIncludeArchived}
        onSelectDoc={navigateToDoc}
        onCreateRootDoc={() => setCreateTarget({ open: true })}
        onCreateSubDoc={(parent) => setCreateTarget({ open: true, parent })}
      />

      <div className="min-w-0">
        <LoadFeedback queries={[docsQuery]} />
        {!effectiveDocId ? (
          docsQuery.isSuccess && (
            <EmptyState
              title={t("docsEmptyTitle")}
              description={t("docsEmptyBody")}
              className="py-16"
              action={
                <Button onClick={() => setCreateTarget({ open: true })}>
                  <PlusIcon />
                  {t("docsNewDoc")}
                </Button>
              }
            />
          )
        ) : detailNotFound ? (
          <div className="grid justify-items-start gap-3 rounded-panel border border-divider bg-surface p-6">
            <h1 className="text-title font-semibold tracking-tight">{t("docsNotFound")}</h1>
            <NavigationLink href={paths.docs(workspace.slug)}>{t("docsBackToIndex")}</NavigationLink>
          </div>
        ) : !detailQuery.data ? (
          <LoadFeedback queries={[detailQuery]} />
        ) : (
          <DocCenterWorkspace
            key={detailQuery.data.id}
            doc={detailQuery.data}
            allDocs={allDocs}
            slug={workspace.slug}
            projects={projects}
            members={members}
            membersTruncated={membersQuery.data?.truncated}
            agents={agents}
            onSelectDoc={navigateToDoc}
            onDeletedDoc={() => {
              setLocalSelectedId(undefined);
              push(paths.docs(workspace.slug));
            }}
            onCommentCreated={() => setInspectorTab("comments")}
            onDraftContentChange={setDraftPreviewContent}
          />
        )}
      </div>

      {detailQuery.data ? (
        <DocInspectorPane
          doc={detailQuery.data}
          activeContent={draftPreviewContent ?? detailQuery.data.content}
          slug={workspace.slug}
          members={members}
          membersTruncated={membersQuery.data?.truncated}
          agents={agents}
          activeTab={inspectorTab}
          onChangeTab={setInspectorTab}
          onAdoptedDoc={(updated) => adoptDocDetail(queryClient, workspace.id, updated)}
        />
      ) : (
        <div className="hidden rounded-panel border border-dashed border-divider/70 bg-surface/50 p-4 text-center text-caption text-muted lg:flex lg:items-center lg:justify-center">
          {t("docsSelectPrompt")}
        </div>
      )}

      {createTarget.open && (
        <CreateDocDialog
          parentId={createTarget.parent?.id ?? null}
          parentTitle={createTarget.parent?.title}
          projects={projects}
          defaultProjectId={projectFilter || createTarget.parent?.projectId || null}
          onCreated={(created) => {
            setCreateTarget({ open: false });
            navigateToDoc(created.id);
          }}
          onClose={() => setCreateTarget({ open: false })}
        />
      )}
    </div>
  );
}
