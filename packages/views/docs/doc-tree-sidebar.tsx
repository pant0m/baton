"use client";

import {
  buildDocKnowledgeTree,
  docCommentsQueryOptions,
  docQueryOptions,
  paths,
  useMoveDocFolderMutation,
  useMoveDocMutation,
  workspaceSearchQueryOptions,
  type DocFolder,
  type DocFolderTreeNode,
  type DocSummary,
  type DocTreeNode,
  type MatchRange,
} from "@baton/core";
import {
  Badge,
  Callout,
  DisclosureChevron,
  Icon,
  IconButton,
  Input,
  LockIcon,
  Menu,
  MoreHorizontalIcon,
  PlusIcon,
  SearchIcon,
  useCopy,
  type MenuAnchor,
  type MenuItem,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type MouseEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { prefetchLiveTicket } from "../shared/live-tickets";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { NavigationLink } from "../platform/navigation";
import { errorMessage } from "../shared/error-message";

function ChevronGlyph({ expanded }: { expanded: boolean }) {
  return <DisclosureChevron expanded={expanded} />;
}

export function displayDocIcon(icon?: string | null): string | null {
  const trimmed = icon?.trim() ?? "";
  if (!trimmed || trimmed === "doc" || trimmed === "document" || trimmed === "file") return null;
  return trimmed;
}

function DocGlyph() {
  return (
    <Icon className="size-3.5 shrink-0">
      <path d="M7 3.5h6.5L18 8v12.5H7z" />
      <path d="M13.5 3.5V8H18" />
    </Icon>
  );
}

function FolderGlyph({ open }: { open: boolean }) {
  return (
    <Icon className="size-3.5 shrink-0">
      {open ? (
        <path d="M3 7.5A1.5 1.5 0 0 1 4.5 6h4.2l1.6 2h9.2A1.5 1.5 0 0 1 21 9.5v8a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z" />
      ) : (
        <path d="M3 6.5A1.5 1.5 0 0 1 4.5 5h4.2l1.6 2h9.2A1.5 1.5 0 0 1 21 8.5v9a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z" />
      )}
    </Icon>
  );
}

function HighlightedSnippet({ text, ranges }: { text: string; ranges: readonly MatchRange[] }) {
  if (!text) return null;
  if (!ranges.length) return <>{text}</>;
  const chars = Array.from(text);
  const parts: Array<{ text: string; hit: boolean }> = [];
  let cursor = 0;
  for (const [start, end] of ranges) {
    const safeStart = Math.max(cursor, Math.min(start, chars.length));
    const safeEnd = Math.max(safeStart, Math.min(end, chars.length));
    if (safeStart > cursor) {
      parts.push({ text: chars.slice(cursor, safeStart).join(""), hit: false });
    }
    if (safeEnd > safeStart) {
      parts.push({ text: chars.slice(safeStart, safeEnd).join(""), hit: true });
    }
    cursor = safeEnd;
  }
  if (cursor < chars.length) {
    parts.push({ text: chars.slice(cursor).join(""), hit: false });
  }
  return (
    <>
      {parts.map((part, idx) =>
        part.hit ? (
          <mark key={idx} className="rounded-xs bg-info-surface px-0.5 text-ink">
            {part.text}
          </mark>
        ) : (
          <Fragment key={idx}>{part.text}</Fragment>
        ),
      )}
    </>
  );
}

interface SidebarActionCallbacks {
  creatingDoc?: boolean;
  canOrganize: boolean;
  canDeleteDoc: (doc: DocSummary) => boolean;
  canDeleteFolder: (folder: DocFolder) => boolean;
  onCreateDocInFolder: (folderId: string) => void;
  onCreateSubfolder: (parentId: string) => void;
  onRenameFolder: (folder: DocFolder) => void;
  onMoveFolder: (folder: DocFolder) => void;
  onDeleteFolder: (folder: DocFolder) => void;
  onCreateSubdoc: (parentDocId: string) => void;
  onRenameDoc: (doc: DocSummary) => void;
  onMoveDoc: (doc: DocSummary) => void;
  onCopyDocLink: (docId: string) => void;
  onDeleteDoc: (doc: DocSummary) => void;
  onPrefetchDocHover: (docId: string) => void;
  onCancelPrefetchDoc: () => void;
  onOpenContextMenu: (
    target: { kind: "doc"; doc: DocSummary } | { kind: "folder"; folder: DocFolder },
    event: MouseEvent<HTMLElement>,
  ) => void;
}

function buildDocRowMenuItems(doc: DocSummary, actions: SidebarActionCallbacks): MenuItem[] {
  const isPrivate = doc.visibility === "private";
  return [
    ...(!isPrivate ? [{
      id: "subdoc",
      label: t("docsNewSubdoc"),
      disabled: Boolean(doc.archivedAt) || Boolean(actions.creatingDoc),
      onSelect: () => actions.onCreateSubdoc(doc.id),
    }] : []),
    {
      id: "rename",
      label: t("docsRenameAction"),
      disabled: Boolean(doc.archivedAt),
      onSelect: () => actions.onRenameDoc(doc),
    },
    ...(!isPrivate && actions.canOrganize ? [{
      id: "move",
      label: t("docsMoveEllipsis"),
      disabled: Boolean(doc.archivedAt),
      onSelect: () => actions.onMoveDoc(doc),
    }] : []),
    {
      id: "copy-link",
      label: t("docCopyLink"),
      onSelect: () => actions.onCopyDocLink(doc.id),
    },
    ...(actions.canDeleteDoc(doc)
      ? [
          {
            id: "delete",
            label: t("delete"),
            danger: true,
            separatorBefore: true,
            onSelect: () => actions.onDeleteDoc(doc),
          },
        ]
      : []),
  ];
}

function buildFolderRowMenuItems(folder: DocFolder, actions: SidebarActionCallbacks): MenuItem[] {
  return [
    {
      id: "new-doc",
      label: t("docsNewDoc"),
      disabled: Boolean(actions.creatingDoc),
      onSelect: () => actions.onCreateDocInFolder(folder.id),
    },
    ...(actions.canOrganize ? [{
      id: "new-folder",
      label: t("docsNewFolder"),
      onSelect: () => actions.onCreateSubfolder(folder.id),
    }, {
      id: "rename",
      label: t("docsRenameAction"),
      onSelect: () => actions.onRenameFolder(folder),
    }, {
      id: "move",
      label: t("docsMoveEllipsis"),
      onSelect: () => actions.onMoveFolder(folder),
    }] : []),
    ...(actions.canDeleteFolder(folder)
      ? [
          {
            id: "delete",
            label: t("delete"),
            danger: true,
            separatorBefore: true,
            onSelect: () => actions.onDeleteFolder(folder),
          },
        ]
      : []),
  ];
}

export type DocTreeDragItem =
  | { kind: "doc"; id: string; parentId: string | null; folderId: string | null }
  | { kind: "folder"; id: string; parentId: string | null };

export function folderAndDescendants(
  folders: readonly Pick<DocFolder, "id" | "parentId">[],
  id: string,
): ReadonlySet<string> {
  const descendants = new Set([id]);
  let changed = true;
  while (changed) {
    changed = false;
    for (const folder of folders) {
      if (folder.parentId && descendants.has(folder.parentId) && !descendants.has(folder.id)) {
        descendants.add(folder.id);
        changed = true;
      }
    }
  }
  return descendants;
}

function dropDisposition(item: DocTreeDragItem, destination: string | null, descendants: ReadonlySet<string>) {
  if (item.kind === "doc") return item.folderId === destination && item.parentId === null ? "same" : "move";
  if (item.id === destination || item.parentId === destination) return "same";
  return destination !== null && descendants.has(destination) ? "cycle" : "move";
}

type DropProps = {
  "data-drop-cycle"?: boolean;
  onDragOver: (event: DragEvent<HTMLElement>) => void;
  onDragLeave: (event: DragEvent<HTMLElement>) => void;
  onDrop: (event: DragEvent<HTMLElement>) => void;
};

function DocBranch({
  nodes,
  slug,
  activeDocId,
  collapsedIds,
  onToggleCollapse,
  onSelectDoc,
  actions,
  dragged,
  dropTarget,
  dropProps,
  onDragStart,
  onDragEnd,
}: {
  nodes: readonly DocTreeNode[];
  slug: string;
  activeDocId?: string;
  collapsedIds: ReadonlySet<string>;
  onToggleCollapse: (key: string) => void;
  onSelectDoc: (docId: string) => void;
  actions: SidebarActionCallbacks;
  dragged: DocTreeDragItem | null;
  dropTarget: string | null | undefined;
  dropProps: (destination: string | null) => DropProps;
  onDragStart: (item: DocTreeDragItem, event: DragEvent<HTMLElement>) => void;
  onDragEnd: () => void;
}) {
  return (
    <ul className="grid gap-0.5">
      {nodes.map((node) => {
        const hasChildren = node.children.length > 0;
        const collapseKey = `doc:${node.doc.id}`;
        const isCollapsed = collapsedIds.has(collapseKey);
        const isSelected = activeDocId === node.doc.id;
        const isDragging = dragged?.kind === "doc" && dragged.id === node.doc.id;
        const dragItem: DocTreeDragItem = {
          kind: "doc",
          id: node.doc.id,
          parentId: node.doc.parentId,
          folderId: node.doc.folderId,
        };
        const destination = node.doc.folderId;
        return (
          <li key={node.doc.id} className="grid gap-0.5">
            <div
              style={{ paddingLeft: `${node.depth * 0.75}rem` }}
              draggable={actions.canOrganize && !node.doc.archivedAt}
              data-doc-node={`doc:${node.doc.id}`}
              {...dropProps(destination)}
              onDragStart={(event) => onDragStart(dragItem, event)}
              onDragEnd={onDragEnd}
              onMouseEnter={() => actions.onPrefetchDocHover(node.doc.id)}
              onMouseLeave={actions.onCancelPrefetchDoc}
              onContextMenu={(event) => actions.onOpenContextMenu({ kind: "doc", doc: node.doc }, event)}
              className={`group flex min-w-0 items-center gap-0.5 rounded-control pr-0.5 transition-[background-color,color,opacity] duration-(--duration-micro) ${
                isDragging ? "opacity-50" : ""
              } ${
                isSelected
                  ? "bg-info-surface/70 text-ink font-medium"
                  : "text-ink/90 hover:bg-surface-subtle"
              }`}
            >
              {hasChildren ? (
                <button
                  type="button"
                  data-row-action="true"
                  aria-expanded={!isCollapsed}
                  aria-label={t(isCollapsed ? "docsTreeExpand" : "docsTreeCollapse", {
                    title: node.doc.title,
                  })}
                  onClick={() => onToggleCollapse(collapseKey)}
                  className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded text-muted hover:text-ink"
                >
                  <ChevronGlyph expanded={!isCollapsed} />
                </button>
              ) : (
                <span
                  aria-hidden="true"
                  className="inline-flex size-6 shrink-0 items-center justify-center text-muted/70"
                >
                  <DocGlyph />
                </span>
              )}

              <NavigationLink
                href={paths.doc(slug, node.doc.id)}
                onClick={() => onSelectDoc(node.doc.id)}
                className="flex min-w-0 flex-1 items-center gap-1.5 py-1.5 text-control no-underline!"
              >
                {displayDocIcon(node.doc.icon) && (
                  <span aria-hidden="true" className="shrink-0">
                    {displayDocIcon(node.doc.icon)}
                  </span>
                )}
                <span className="min-w-0 flex-1 truncate">{node.doc.title}</span>
                {node.doc.archivedAt && (
                  <Badge tone="neutral">{t("archived")}</Badge>
                )}
              </NavigationLink>

              <Menu
                label={t("docsDocActions", { title: node.doc.title })}
                icon={<MoreHorizontalIcon />}
                align="end"
                triggerClassName="size-6 shrink-0 px-0! text-muted opacity-0 transition-opacity hover:text-ink group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 aria-[expanded=true]:opacity-100"
                panelClassName="w-40"
                items={buildDocRowMenuItems(node.doc, actions)}
              />
            </div>

            {hasChildren && !isCollapsed && (
              <DocBranch
                nodes={node.children}
                slug={slug}
                activeDocId={activeDocId}
                collapsedIds={collapsedIds}
                onToggleCollapse={onToggleCollapse}
                onSelectDoc={onSelectDoc}
                actions={actions}
                dragged={dragged}
                dropTarget={dropTarget}
                dropProps={dropProps}
                onDragStart={onDragStart}
                onDragEnd={onDragEnd}
              />
            )}
          </li>
        );
      })}
    </ul>
  );
}

function FolderBranch({
  nodes,
  slug,
  activeDocId,
  collapsedIds,
  onToggleCollapse,
  onSelectDoc,
  actions,
  dragged,
  dropTarget,
  dropProps,
  onDragStart,
  onDragEnd,
}: {
  nodes: readonly DocFolderTreeNode[];
  slug: string;
  activeDocId?: string;
  collapsedIds: ReadonlySet<string>;
  onToggleCollapse: (key: string) => void;
  onSelectDoc: (docId: string) => void;
  actions: SidebarActionCallbacks;
  dragged: DocTreeDragItem | null;
  dropTarget: string | null | undefined;
  dropProps: (destination: string | null) => DropProps;
  onDragStart: (item: DocTreeDragItem, event: DragEvent<HTMLElement>) => void;
  onDragEnd: () => void;
}) {
  return (
    <ul className="grid gap-0.5">
      {nodes.map((node) => {
        const collapseKey = `folder:${node.folder.id}`;
        const isCollapsed = collapsedIds.has(collapseKey);
        const hasContent = node.subfolders.length > 0 || node.docs.length > 0;
        const dragItem: DocTreeDragItem = {
          kind: "folder",
          id: node.folder.id,
          parentId: node.folder.parentId,
        };
        const activeDrop = Boolean(dragged && dropTarget === node.folder.id);
        const isDragging = dragged?.kind === "folder" && dragged.id === node.folder.id;
        return (
          <li key={node.folder.id} className="grid gap-0.5">
            <div
              style={{ paddingLeft: `${node.depth * 0.75}rem` }}
              draggable={actions.canOrganize}
              data-doc-folder={node.folder.id}
              {...dropProps(node.folder.id)}
              onDragStart={(event) => onDragStart(dragItem, event)}
              onDragEnd={onDragEnd}
              onContextMenu={(event) => actions.onOpenContextMenu({ kind: "folder", folder: node.folder }, event)}
              className={`group flex min-w-0 items-center gap-0.5 rounded-control pr-0.5 text-ink/90 transition-[background-color,color,opacity] duration-(--duration-micro) hover:bg-surface-subtle ${
                isDragging ? "opacity-50" : ""
              } ${
                activeDrop ? "bg-info-surface/35 ring-1 ring-action data-[drop-cycle=true]:cursor-not-allowed data-[drop-cycle=true]:bg-danger-surface/35 data-[drop-cycle=true]:ring-danger-ink/50" : ""
              }`}
            >
              <button
                type="button"
                data-row-action="true"
                aria-expanded={!isCollapsed}
                aria-label={t(isCollapsed ? "docsTreeExpandFolder" : "docsTreeCollapseFolder", {
                  name: node.folder.name,
                })}
                onClick={() => onToggleCollapse(collapseKey)}
                className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded text-muted hover:text-ink"
              >
                <ChevronGlyph expanded={!isCollapsed} />
              </button>

              <button
                type="button"
                onClick={() => onToggleCollapse(collapseKey)}
                className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 py-1.5 text-left text-control font-medium text-ink"
              >
                <span aria-hidden="true" className="shrink-0 text-muted">
                  <FolderGlyph open={!isCollapsed} />
                </span>
                <span className="min-w-0 flex-1 truncate">{node.folder.name}</span>
              </button>

              <button
                type="button"
                data-row-action="true"
                aria-label={t("docsNewDocInFolder", { name: node.folder.name })}
                title={t("docsNewDoc")}
                disabled={Boolean(actions.creatingDoc)}
                onClick={() => actions.onCreateDocInFolder(node.folder.id)}
                className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded text-muted opacity-0 transition-opacity hover:bg-surface hover:text-ink group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 disabled:pointer-events-none disabled:opacity-40"
              >
                <PlusIcon />
              </button>

              <Menu
                label={t("docsFolderActions", { name: node.folder.name })}
                icon={<MoreHorizontalIcon />}
                align="end"
                triggerClassName="size-6 shrink-0 px-0! text-muted opacity-0 transition-opacity hover:text-ink group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 aria-[expanded=true]:opacity-100"
                panelClassName="w-40"
                items={buildFolderRowMenuItems(node.folder, actions)}
              />
            </div>

            {!isCollapsed && (
              <div className="grid gap-0.5" {...dropProps(node.folder.id)}>
                {hasContent ? (
                  <>
                    {node.subfolders.length > 0 && (
                      <FolderBranch
                        nodes={node.subfolders}
                        slug={slug}
                        activeDocId={activeDocId}
                        collapsedIds={collapsedIds}
                        onToggleCollapse={onToggleCollapse}
                        onSelectDoc={onSelectDoc}
                        actions={actions}
                        dragged={dragged}
                        dropTarget={dropTarget}
                        dropProps={dropProps}
                        onDragStart={onDragStart}
                        onDragEnd={onDragEnd}
                      />
                    )}
                    {node.docs.length > 0 && (
                      <DocBranch
                        nodes={node.docs}
                        slug={slug}
                        activeDocId={activeDocId}
                        collapsedIds={collapsedIds}
                        onToggleCollapse={onToggleCollapse}
                        onSelectDoc={onSelectDoc}
                        actions={actions}
                        dragged={dragged}
                        dropTarget={dropTarget}
                        dropProps={dropProps}
                        onDragStart={onDragStart}
                        onDragEnd={onDragEnd}
                      />
                    )}
                  </>
                ) : (
                  <p
                    style={{ paddingLeft: `${(node.depth + 1) * 0.75 + 1.5}rem` }}
                    className="py-1 text-caption text-muted"
                  >
                    {t("docsEmptyFolder")}
                  </p>
                )}
              </div>
            )}
          </li>
        );
      })}
    </ul>
  );
}

export function DocTreeSidebar({
  workspaceId,
  slug,
  folders = [],
  docs,
  activeDocId,
  archivedCount = 0,
  includeArchived,
  creatingDoc = false,
  onChangeIncludeArchived,
  onSelectDoc,
  onCreateRootDoc,
  onCreateFolder,
  onCreateDocInFolder,
  onRenameFolder,
  onMoveFolder,
  onDeleteFolder,
  onCreateSubdoc,
  onRenameDoc,
  onMoveDoc,
  onDeleteDoc,
  canDeleteDoc = () => true,
  canDeleteFolder = () => true,
  canOrganize = true,
  canCreatePrivate = false,
  onCreatePrivateDoc,
}: {
  workspaceId: string;
  slug: string;
  folders?: readonly DocFolder[];
  docs: readonly DocSummary[];
  activeDocId?: string;
  archivedCount?: number;
  includeArchived: boolean;
  creatingDoc?: boolean;
  onChangeIncludeArchived: (include: boolean) => void;
  onSelectDoc: (docId: string) => void;
  onCreateRootDoc: () => void;
  onCreateFolder: (parentId: string | null) => void;
  onCreateDocInFolder: (folderId: string) => void;
  onRenameFolder: (folder: DocFolder) => void;
  onMoveFolder: (folder: DocFolder) => void;
  onDeleteFolder: (folder: DocFolder) => void;
  onCreateSubdoc: (parentDocId: string) => void;
  onRenameDoc: (doc: DocSummary) => void;
  onMoveDoc: (doc: DocSummary) => void;
  onDeleteDoc: (doc: DocSummary) => void;
  canDeleteDoc?: (doc: DocSummary) => boolean;
  canDeleteFolder?: (folder: DocFolder) => boolean;
  /** Folders and moves; without it the tree only opens and creates documents. */
  canOrganize?: boolean;
  canCreatePrivate?: boolean;
  onCreatePrivateDoc?: () => void;
}) {
  const api = useApi();
  const queryClient = useQueryClient();
  const desktop = useDesktopState(useDesktopBridge());
  const shareOrigin = desktop?.serverUrl || globalThis.location?.origin || "";
  const { copy } = useCopy();
  const moveDoc = useMoveDocMutation(api, workspaceId);
  const moveFolder = useMoveDocFolderMutation(api, workspaceId);

  const [searchQuery, setSearchQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());
  const [dragged, setDragged] = useState<DocTreeDragItem | null>(null);
  const [dropTarget, setDropTarget] = useState<string | null | undefined>(undefined);
  const [moveError, setMoveError] = useState<unknown>();
  const [contextMenu, setContextMenu] = useState<{
    target: { kind: "doc"; doc: DocSummary } | { kind: "folder"; folder: DocFolder };
    anchor: MenuAnchor;
  } | null>(null);
  const prefetchTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(
    () => () => {
      if (prefetchTimerRef.current) clearTimeout(prefetchTimerRef.current);
    },
    [],
  );

  const cancelPrefetchDoc = useCallback(() => {
    if (prefetchTimerRef.current) {
      clearTimeout(prefetchTimerRef.current);
      prefetchTimerRef.current = null;
    }
  }, []);

  const prefetchDocOnHover = useCallback(
    (docId: string) => {
      cancelPrefetchDoc();
      prefetchTimerRef.current = setTimeout(() => {
        void queryClient.prefetchQuery(docQueryOptions(api, workspaceId, docId));
        void queryClient.prefetchQuery(docCommentsQueryOptions(api, workspaceId, docId));
        prefetchLiveTicket({ workspaceId, kind: "doc", id: docId }, () =>
          api.docCollabTicket(docId, { workspaceId }),
        );
      }, 80);
    },
    [api, cancelPrefetchDoc, queryClient, workspaceId],
  );

  const trimmedQuery = searchQuery.trim();

  useEffect(() => {
    if (!trimmedQuery) {
      setDebouncedQuery("");
      return;
    }
    const timer = setTimeout(() => setDebouncedQuery(trimmedQuery), 200);
    return () => clearTimeout(timer);
  }, [trimmedQuery]);

  const serverSearchQuery = useQuery({
    ...workspaceSearchQueryOptions(api, workspaceId, {
      q: debouncedQuery,
      category: "doc",
      limit: 30,
    }),
    enabled: debouncedQuery.length > 0,
  });

  const instantTitleMatches = useMemo(() => {
    if (!trimmedQuery) return [];
    const needle = trimmedQuery.toLowerCase();
    return docs.filter((doc) => doc.title.toLowerCase().includes(needle));
  }, [docs, trimmedQuery]);

  const mergedSearchResults = useMemo(() => {
    if (!trimmedQuery) return [];
    const seen = new Set<string>();
    const results: Array<{
      docId: string;
      title: string;
      icon?: string | null;
      snippet: string;
      matchRanges: readonly MatchRange[];
      archivedAt?: string | null;
      isPrivate?: boolean;
    }> = [];

    for (const item of serverSearchQuery.data?.results ?? []) {
      const docId = item.docId ?? item.id;
      if (seen.has(docId)) continue;
      seen.add(docId);
      const localDoc = docs.find((d) => d.id === docId);
      results.push({
        docId,
        title: localDoc?.title ?? item.title,
        icon: localDoc?.icon,
        snippet: item.snippet,
        matchRanges: item.matchRanges,
        archivedAt: localDoc?.archivedAt,
        isPrivate: localDoc?.visibility === "private",
      });
    }

    for (const doc of instantTitleMatches) {
      if (seen.has(doc.id)) continue;
      seen.add(doc.id);
      results.push({
        docId: doc.id,
        title: doc.title,
        icon: doc.icon,
        snippet: "",
        matchRanges: [],
        archivedAt: doc.archivedAt,
        isPrivate: doc.visibility === "private",
      });
    }
    return results;
  }, [docs, instantTitleMatches, serverSearchQuery.data?.results, trimmedQuery]);

  const privateDocs = useMemo(
    () => docs.filter((doc) => doc.visibility === "private"),
    [docs],
  );
  const workspaceDocs = useMemo(
    () => docs.filter((doc) => doc.visibility !== "private"),
    [docs],
  );
  const knowledgeTree = useMemo(
    () => buildDocKnowledgeTree(folders, workspaceDocs),
    [folders, workspaceDocs],
  );

  function handleDragStart(item: DocTreeDragItem, event: DragEvent<HTMLElement>) {
    const targetEl = event.target instanceof HTMLElement ? event.target : null;
    if (!canOrganize || targetEl?.closest('[data-row-action="true"], [aria-haspopup="menu"]')) {
      event.preventDefault();
      return;
    }
    event.stopPropagation();
    event.dataTransfer.effectAllowed = "move";
    const payload = JSON.stringify(item);
    event.dataTransfer.setData("application/x-baton-doc-tree-item", payload);
    event.dataTransfer.setData("text/plain", payload);
    setMoveError(undefined);
    setDragged(item);
  }

  function handleDragEnd() {
    setDragged(null);
    setDropTarget(undefined);
  }

  const descendants = useMemo(() => dragged?.kind === "folder" ? folderAndDescendants(folders, dragged.id) : new Set<string>(), [dragged, folders]);
  useEffect(() => {
    if (!dragged || typeof dropTarget !== "string" || descendants.has(dropTarget)) return;
    const key = `folder:${dropTarget}`;
    if (!collapsedIds.has(key)) return;
    const timer = setTimeout(() => expandNode(key), 500);
    return () => clearTimeout(timer);
  }, [collapsedIds, descendants, dragged, dropTarget]);
  function dropProps(destination: string | null): DropProps {
    const disposition = dragged && dropDisposition(dragged, destination, descendants);
    return {
      "data-drop-cycle": dropTarget === destination && disposition === "cycle" || undefined,
      onDragOver: (event) => {
        if (!dragged) return;
        event.stopPropagation();
        if (disposition === "same") {
          setDropTarget(undefined);
          return;
        }
        event.preventDefault();
        event.dataTransfer.dropEffect = "move";
        setDropTarget(destination);
      },
      onDragLeave: (event) => {
        event.stopPropagation();
        const related = event.relatedTarget;
        if (related instanceof Node && event.currentTarget.contains(related)) return;
        setDropTarget((current) => (current === destination ? undefined : current));
      },
      onDrop: (event) => {
        if (!dragged) return;
        event.preventDefault();
        event.stopPropagation();
        if (disposition !== "move") {
          if (disposition === "cycle") setMoveError(t("docsFolderCycleError"));
          setDragged(null);
          setDropTarget(undefined);
          return;
        }
        const item = dragged;
        setDragged(null);
        setDropTarget(undefined);
        setMoveError(undefined);
        if (destination) expandNode(`folder:${destination}`);
        const request = item.kind === "doc"
          ? moveDoc.mutateAsync({
              id: item.id,
              input: { parentId: null, folderId: destination },
            })
          : moveFolder.mutateAsync({ id: item.id, input: { parentId: destination } });
        void request.catch((error: unknown) => setMoveError(error));
      },
    };
  }

  function toggleCollapse(key: string) {
    setCollapsedIds((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  function expandNode(key: string) {
    setCollapsedIds((prev) => {
      if (!prev.has(key)) return prev;
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  }

  const rowActions: SidebarActionCallbacks = {
    creatingDoc,
    canOrganize,
    canDeleteDoc,
    canDeleteFolder,
    onCreateDocInFolder: (folderId) => {
      expandNode(`folder:${folderId}`);
      onCreateDocInFolder(folderId);
    },
    onCreateSubfolder: (parentId) => {
      expandNode(`folder:${parentId}`);
      onCreateFolder(parentId);
    },
    onRenameFolder,
    onMoveFolder,
    onDeleteFolder,
    onCreateSubdoc: (parentDocId) => {
      expandNode(`doc:${parentDocId}`);
      onCreateSubdoc(parentDocId);
    },
    onRenameDoc,
    onMoveDoc,
    onCopyDocLink: (docId) => {
      const target = shareOrigin
        ? new URL(paths.doc(slug, docId), shareOrigin).href
        : paths.doc(slug, docId);
      void copy(target);
    },
    onDeleteDoc,
    onPrefetchDocHover: prefetchDocOnHover,
    onCancelPrefetchDoc: cancelPrefetchDoc,
    onOpenContextMenu: (target, event) => {
      if (event.shiftKey) return;
      const trigger = event.currentTarget.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
      if (!trigger) return;
      event.preventDefault();
      setContextMenu({
        target,
        anchor: { trigger, point: { x: event.clientX, y: event.clientY } },
      });
    },
  };

  const hasTreeItems = knowledgeTree.folders.length > 0 || knowledgeTree.rootDocs.length > 0;

  return (
    <aside
      aria-label={t("docsSidebarLabel")}
      className="flex min-w-0 flex-col gap-3 rounded-panel border border-divider/80 bg-surface p-3.5 shadow-(--shadow-card)"
    >
      <div className="flex items-center justify-between gap-2">
        <h2 className="min-w-0 truncate text-control font-semibold text-ink">{t("navDocs")}</h2>
        <Menu
          label={t("docsCreateMenu")}
          icon={<PlusIcon />}
          align="end"
          triggerClassName="size-7 px-0!"
          panelClassName="w-40"
          items={[
            {
              id: "new-doc",
              label: t("docsNewDoc"),
              disabled: creatingDoc,
              onSelect: () => onCreateRootDoc(),
            },
            ...(canCreatePrivate && onCreatePrivateDoc ? [{
              id: "new-private-doc",
              label: t("docsNewPrivateDoc"),
              disabled: creatingDoc,
              onSelect: () => onCreatePrivateDoc(),
            }] : []),
            ...(canOrganize ? [{
              id: "new-folder",
              label: t("docsNewFolder"),
              onSelect: () => onCreateFolder(null),
            }] : []),
          ]}
        />
      </div>

      <div className="relative">
        <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted">
          <SearchIcon />
        </span>
        <Input
          type="search"
          aria-label={t("docsSearchPlaceholder")}
          placeholder={t("docsSearchPlaceholder")}
          value={searchQuery}
          onChange={(event) => setSearchQuery(event.currentTarget.value)}
          className="h-8 pl-8 text-caption"
        />
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto pt-0.5">
        {trimmedQuery ? (
          <div className="grid gap-1.5">
            {serverSearchQuery.isFetching && (
              <p className="px-2 py-1 text-caption text-muted">{t("docsSearchSearching")}</p>
            )}
            {mergedSearchResults.length > 0 ? (
              <ul className="grid gap-1">
                {mergedSearchResults.map((hit) => {
                  const isSelected = activeDocId === hit.docId;
                  return (
                    <li key={hit.docId}>
                      <NavigationLink
                        href={paths.doc(slug, hit.docId)}
                        onClick={() => onSelectDoc(hit.docId)}
                        className={`grid gap-0.5 rounded-control px-2 py-1.5 text-control no-underline! transition-colors ${
                          isSelected
                            ? "bg-info-surface/70 text-ink font-medium"
                            : "text-ink/90 hover:bg-surface-subtle"
                        }`}
                      >
                        <span className="flex min-w-0 items-center gap-1.5">
                          <span aria-hidden="true" className="shrink-0 text-muted">
                            {displayDocIcon(hit.icon) ?? <DocGlyph />}
                          </span>
                          <span className="min-w-0 flex-1 truncate">{hit.title}</span>
                          {hit.isPrivate && (
                            <span title={t("docPrivateBadge")} className="shrink-0 text-muted">
                              <LockIcon className="size-3 shrink-0" />
                            </span>
                          )}
                          {hit.archivedAt && (
                            <Badge tone="neutral">{t("archived")}</Badge>
                          )}
                        </span>
                        {hit.snippet && (
                          <span className="line-clamp-2 pl-5 text-caption font-normal text-muted">
                            <HighlightedSnippet text={hit.snippet} ranges={hit.matchRanges} />
                          </span>
                        )}
                      </NavigationLink>
                    </li>
                  );
                })}
              </ul>
            ) : (
              !serverSearchQuery.isFetching && (
                <p className="px-2 py-4 text-center text-caption text-muted">
                  {t("docsSearchEmpty")}
                </p>
              )
            )}
          </div>
        ) : (
          <div className="grid min-h-full content-start gap-3">
            {(canCreatePrivate || privateDocs.length > 0) && (
              <section aria-label={t("docsPrivateSection")} className="grid gap-1">
                <div className="flex items-center justify-between gap-1 px-2">
                  <span className="inline-flex items-center gap-1 text-dense font-semibold tracking-wide text-muted">
                    <LockIcon className="size-3 shrink-0" />
                    <span>{t("docsPrivateSection")}</span>
                  </span>
                  {canCreatePrivate && onCreatePrivateDoc && (
                    <IconButton
                      size="sm"
                      aria-label={t("docsNewPrivateDoc")}
                      disabled={creatingDoc}
                      onClick={() => onCreatePrivateDoc()}
                      className="size-5! text-muted hover:text-ink"
                    >
                      <PlusIcon />
                    </IconButton>
                  )}
                </div>
                {privateDocs.length > 0 && (
                  <ul className="grid gap-0.5">
                    {privateDocs.map((doc) => {
                      const isSelected = activeDocId === doc.id;
                      return (
                        <li key={doc.id}>
                          <div
                            data-doc-node={`private-doc:${doc.id}`}
                            onMouseEnter={() => rowActions.onPrefetchDocHover(doc.id)}
                            onMouseLeave={rowActions.onCancelPrefetchDoc}
                            onContextMenu={(event) => rowActions.onOpenContextMenu({ kind: "doc", doc }, event)}
                            className={`group flex min-w-0 items-center gap-0.5 rounded-control pr-0.5 transition-[background-color,color] duration-(--duration-micro) ${
                              isSelected
                                ? "bg-info-surface/70 text-ink font-medium"
                                : "text-ink/90 hover:bg-surface-subtle"
                            }`}
                          >
                            <span
                              aria-hidden="true"
                              className="inline-flex size-6 shrink-0 items-center justify-center text-muted/70"
                            >
                              <LockIcon className="size-3 shrink-0" />
                            </span>
                            <NavigationLink
                              href={paths.doc(slug, doc.id)}
                              onClick={() => onSelectDoc(doc.id)}
                              className="flex min-w-0 flex-1 items-center gap-1.5 py-1.5 text-control no-underline!"
                            >
                              {displayDocIcon(doc.icon) && (
                                <span aria-hidden="true" className="shrink-0">
                                  {displayDocIcon(doc.icon)}
                                </span>
                              )}
                              <span className="min-w-0 flex-1 truncate">{doc.title}</span>
                              {doc.archivedAt && (
                                <Badge tone="neutral">{t("archived")}</Badge>
                              )}
                            </NavigationLink>
                            <Menu
                              label={t("docsDocActions", { title: doc.title })}
                              icon={<MoreHorizontalIcon />}
                              align="end"
                              triggerClassName="size-6 shrink-0 px-0! text-muted opacity-0 transition-opacity hover:text-ink group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 aria-[expanded=true]:opacity-100"
                              panelClassName="w-40"
                              items={buildDocRowMenuItems(doc, rowActions)}
                            />
                          </div>
                        </li>
                      );
                    })}
                  </ul>
                )}
              </section>
            )}

            <section aria-label={t("docsWorkspaceSection")} className="grid gap-1">
              {(canCreatePrivate || privateDocs.length > 0) && (
                <div className="px-2 text-dense font-semibold tracking-wide text-muted">
                  {t("docsWorkspaceSection")}
                </div>
              )}
              {hasTreeItems ? (
                <div
                  {...dropProps(null)}
                  className={`grid content-start gap-1 rounded-control transition-colors ${
                    dragged && dropTarget === null ? "bg-info-surface/30" : ""
                  }`}
                >
                  {knowledgeTree.folders.length > 0 && (
                    <FolderBranch
                      nodes={knowledgeTree.folders}
                      slug={slug}
                      activeDocId={activeDocId}
                      collapsedIds={collapsedIds}
                      onToggleCollapse={toggleCollapse}
                      onSelectDoc={onSelectDoc}
                      actions={rowActions}
                      dragged={dragged}
                      dropTarget={dropTarget}
                      dropProps={dropProps}
                      onDragStart={handleDragStart}
                      onDragEnd={handleDragEnd}
                    />
                  )}
                  {knowledgeTree.rootDocs.length > 0 && (
                    <DocBranch
                      nodes={knowledgeTree.rootDocs}
                      slug={slug}
                      activeDocId={activeDocId}
                      collapsedIds={collapsedIds}
                      onToggleCollapse={toggleCollapse}
                      onSelectDoc={onSelectDoc}
                      actions={rowActions}
                      dragged={dragged}
                      dropTarget={dropTarget}
                      dropProps={dropProps}
                      onDragStart={handleDragStart}
                      onDragEnd={handleDragEnd}
                    />
                  )}
                </div>
              ) : (
                <p className="px-2 py-4 text-center text-caption text-muted">{t("docsSelectPrompt")}</p>
              )}
            </section>
          </div>
        )}
      </div>

      {moveError !== undefined && (
        <Callout tone="warning" role="alert">
          {typeof moveError === "string" ? moveError : errorMessage(moveError)}
        </Callout>
      )}

      {dragged && (
        <div
          data-doc-drop-root
          {...dropProps(null)}
          className={`rounded-control border border-dashed border-divider px-2 py-2 text-center text-caption text-muted transition-colors ${
            dropTarget === null ? "border-action bg-info-surface/40 text-ink" : ""
          }`}
        >
          {t("docsDropToRoot")}
        </div>
      )}

      {contextMenu && (
        <Menu
          key={`${contextMenu.target.kind}:${contextMenu.target.kind === "doc" ? contextMenu.target.doc.id : contextMenu.target.folder.id}:${contextMenu.anchor.point?.x ?? 0}:${contextMenu.anchor.point?.y ?? 0}`}
          anchor={contextMenu.anchor}
          onDismiss={() => setContextMenu(null)}
          panelClassName="w-40"
          label={
            contextMenu.target.kind === "doc"
              ? t("docsDocActions", { title: contextMenu.target.doc.title })
              : t("docsFolderActions", { name: contextMenu.target.folder.name })
          }
          items={
            contextMenu.target.kind === "doc"
              ? buildDocRowMenuItems(contextMenu.target.doc, rowActions)
              : buildFolderRowMenuItems(contextMenu.target.folder, rowActions)
          }
        />
      )}

      {(archivedCount > 0 || includeArchived) && (
        <div className="border-t border-divider pt-2">
          <button
            type="button"
            aria-pressed={includeArchived}
            onClick={() => onChangeIncludeArchived(!includeArchived)}
            className="w-full cursor-pointer rounded-control px-2 py-1 text-left text-caption text-muted transition-colors hover:bg-surface-subtle hover:text-ink"
          >
            {includeArchived
              ? t("docsHideArchived")
              : t("docsShowArchivedCount", { count: archivedCount })}
          </button>
        </div>
      )}
    </aside>
  );
}
