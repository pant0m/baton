"use client";

import {
  buildDocKnowledgeTree,
  paths,
  workspaceSearchQueryOptions,
  type DocFolder,
  type DocFolderTreeNode,
  type DocSummary,
  type DocTreeNode,
  type MatchRange,
} from "@baton/core";
import {
  Badge,
  Icon,
  Input,
  Menu,
  MoreHorizontalIcon,
  PlusIcon,
  SearchIcon,
  useCopy,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { Fragment, useEffect, useMemo, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { NavigationLink } from "../platform/navigation";

function ChevronGlyph({ expanded }: { expanded: boolean }) {
  return (
    <Icon className="size-3.5 shrink-0">
      {expanded ? <path d="m6 9 6 6 6-6" /> : <path d="m9 6 6 6-6 6" />}
    </Icon>
  );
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
}

function DocBranch({
  nodes,
  slug,
  activeDocId,
  collapsedIds,
  onToggleCollapse,
  onSelectDoc,
  actions,
}: {
  nodes: readonly DocTreeNode[];
  slug: string;
  activeDocId?: string;
  collapsedIds: ReadonlySet<string>;
  onToggleCollapse: (key: string) => void;
  onSelectDoc: (docId: string) => void;
  actions: SidebarActionCallbacks;
}) {
  return (
    <ul className="grid gap-0.5">
      {nodes.map((node) => {
        const hasChildren = node.children.length > 0;
        const collapseKey = `doc:${node.doc.id}`;
        const isCollapsed = collapsedIds.has(collapseKey);
        const isSelected = activeDocId === node.doc.id;
        return (
          <li key={node.doc.id} className="grid gap-0.5">
            <div
              style={{ paddingLeft: `${node.depth * 0.75}rem` }}
              className={`group flex min-w-0 items-center gap-0.5 rounded-control pr-0.5 transition-colors ${
                isSelected
                  ? "bg-info-surface/70 text-ink font-medium"
                  : "text-ink/90 hover:bg-surface-subtle"
              }`}
            >
              {hasChildren ? (
                <button
                  type="button"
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
                  <Badge tone="neutral">{t("docArchivedBadge")}</Badge>
                )}
              </NavigationLink>

              <Menu
                label={t("docsDocActions", { title: node.doc.title })}
                icon={<MoreHorizontalIcon />}
                align="end"
                triggerClassName="size-6 shrink-0 px-0! text-muted opacity-0 transition-opacity hover:text-ink group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 aria-[expanded=true]:opacity-100"
                panelClassName="w-40"
                items={[
                  {
                    id: "subdoc",
                    label: t("docsNewSubdoc"),
                    disabled: Boolean(node.doc.archivedAt) || Boolean(actions.creatingDoc),
                    onSelect: () => actions.onCreateSubdoc(node.doc.id),
                  },
                  {
                    id: "rename",
                    label: t("docsRenameAction"),
                    disabled: Boolean(node.doc.archivedAt),
                    onSelect: () => actions.onRenameDoc(node.doc),
                  },
                  {
                    id: "move",
                    label: t("docsMoveEllipsis"),
                    disabled: Boolean(node.doc.archivedAt),
                    onSelect: () => actions.onMoveDoc(node.doc),
                  },
                  {
                    id: "copy-link",
                    label: t("docCopyLink"),
                    onSelect: () => actions.onCopyDocLink(node.doc.id),
                  },
                  {
                    id: "delete",
                    label: t("docDeleteAction"),
                    onSelect: () => actions.onDeleteDoc(node.doc),
                  },
                ]}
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
}: {
  nodes: readonly DocFolderTreeNode[];
  slug: string;
  activeDocId?: string;
  collapsedIds: ReadonlySet<string>;
  onToggleCollapse: (key: string) => void;
  onSelectDoc: (docId: string) => void;
  actions: SidebarActionCallbacks;
}) {
  return (
    <ul className="grid gap-0.5">
      {nodes.map((node) => {
        const collapseKey = `folder:${node.folder.id}`;
        const isCollapsed = collapsedIds.has(collapseKey);
        const hasContent = node.subfolders.length > 0 || node.docs.length > 0;
        return (
          <li key={node.folder.id} className="grid gap-0.5">
            <div
              style={{ paddingLeft: `${node.depth * 0.75}rem` }}
              className="group flex min-w-0 items-center gap-0.5 rounded-control pr-0.5 text-ink/90 transition-colors hover:bg-surface-subtle"
            >
              <button
                type="button"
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

              <Menu
                label={t("docsFolderActions", { name: node.folder.name })}
                icon={<MoreHorizontalIcon />}
                align="end"
                triggerClassName="size-6 shrink-0 px-0! text-muted opacity-0 transition-opacity hover:text-ink group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 aria-[expanded=true]:opacity-100"
                panelClassName="w-40"
                items={[
                  {
                    id: "new-doc",
                    label: t("docsNewDoc"),
                    disabled: Boolean(actions.creatingDoc),
                    onSelect: () => actions.onCreateDocInFolder(node.folder.id),
                  },
                  {
                    id: "new-folder",
                    label: t("docsNewFolder"),
                    onSelect: () => actions.onCreateSubfolder(node.folder.id),
                  },
                  {
                    id: "rename",
                    label: t("docsRenameAction"),
                    onSelect: () => actions.onRenameFolder(node.folder),
                  },
                  {
                    id: "move",
                    label: t("docsMoveEllipsis"),
                    onSelect: () => actions.onMoveFolder(node.folder),
                  },
                  {
                    id: "delete",
                    label: t("docDeleteAction"),
                    onSelect: () => actions.onDeleteFolder(node.folder),
                  },
                ]}
              />
            </div>

            {!isCollapsed && hasContent && (
              <div className="grid gap-0.5">
                {node.subfolders.length > 0 && (
                  <FolderBranch
                    nodes={node.subfolders}
                    slug={slug}
                    activeDocId={activeDocId}
                    collapsedIds={collapsedIds}
                    onToggleCollapse={onToggleCollapse}
                    onSelectDoc={onSelectDoc}
                    actions={actions}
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
                  />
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
}) {
  const api = useApi();
  const desktop = useDesktopState(useDesktopBridge());
  const shareOrigin = desktop?.serverUrl || globalThis.location?.origin || "";
  const { copy } = useCopy();

  const [searchQuery, setSearchQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());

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
      });
    }
    return results;
  }, [docs, instantTitleMatches, serverSearchQuery.data?.results, trimmedQuery]);

  const knowledgeTree = useMemo(
    () => buildDocKnowledgeTree(folders, docs),
    [folders, docs],
  );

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
  };

  const hasTreeItems = knowledgeTree.folders.length > 0 || knowledgeTree.rootDocs.length > 0;

  return (
    <aside
      aria-label={t("docsSidebarLabel")}
      className="flex min-w-0 flex-col gap-3 rounded-panel border border-divider/80 bg-surface p-3.5 shadow-(--shadow-card)"
    >
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-control font-semibold text-ink">{t("navDocs")}</h2>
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
            {
              id: "new-folder",
              label: t("docsNewFolder"),
              onSelect: () => onCreateFolder(null),
            },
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
                          {hit.archivedAt && (
                            <Badge tone="neutral">{t("docArchivedBadge")}</Badge>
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
        ) : hasTreeItems ? (
          <div className="grid gap-1">
            {knowledgeTree.folders.length > 0 && (
              <FolderBranch
                nodes={knowledgeTree.folders}
                slug={slug}
                activeDocId={activeDocId}
                collapsedIds={collapsedIds}
                onToggleCollapse={toggleCollapse}
                onSelectDoc={onSelectDoc}
                actions={rowActions}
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
              />
            )}
          </div>
        ) : (
          <p className="px-2 py-4 text-center text-caption text-muted">{t("docsSelectPrompt")}</p>
        )}
      </div>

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
