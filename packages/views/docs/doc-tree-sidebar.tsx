"use client";

import {
  buildDocTree,
  paths,
  type DocSummary,
  type DocTreeNode,
  type ProjectListItem,
} from "@baton/core";
import {
  Badge,
  Button,
  Checkbox,
  Icon,
  IconButton,
  Input,
  PlusIcon,
  SearchIcon,
  Select,
} from "@baton/ui";
import { useMemo, useState } from "react";
import { t } from "../i18n";
import { NavigationLink } from "../platform/navigation";

function ChevronGlyph({ expanded }: { expanded: boolean }) {
  return (
    <Icon>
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
    <Icon>
      <path d="M7 3.5h6.5L18 8v12.5H7z" />
      <path d="M13.5 3.5V8H18" />
    </Icon>
  );
}

function TreeBranch({
  nodes,
  slug,
  activeDocId,
  collapsedIds,
  onToggleCollapse,
  onSelectDoc,
  onCreateSubDoc,
}: {
  nodes: readonly DocTreeNode[];
  slug: string;
  activeDocId?: string;
  collapsedIds: ReadonlySet<string>;
  onToggleCollapse: (docId: string) => void;
  onSelectDoc: (docId: string) => void;
  onCreateSubDoc: (parent: DocSummary) => void;
}) {
  return (
    <ul className="grid gap-0.5">
      {nodes.map((node) => {
        const hasChildren = node.children.length > 0;
        const isCollapsed = collapsedIds.has(node.doc.id);
        const isSelected = activeDocId === node.doc.id;
        return (
          <li key={node.doc.id} className="grid gap-0.5">
            <div
              style={{ paddingLeft: `${node.depth * 0.75}rem` }}
              className={`group flex min-w-0 items-center gap-1 rounded-control pr-1 transition-colors ${
                isSelected ? "bg-info-surface/70 text-ink font-medium" : "text-ink/90 hover:bg-surface-subtle"
              }`}
            >
              {hasChildren ? (
                <button
                  type="button"
                  aria-expanded={!isCollapsed}
                  aria-label={t(isCollapsed ? "docsTreeExpand" : "docsTreeCollapse", { title: node.doc.title })}
                  onClick={() => onToggleCollapse(node.doc.id)}
                  className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded text-muted hover:text-ink"
                >
                  <ChevronGlyph expanded={!isCollapsed} />
                </button>
              ) : (
                <span aria-hidden="true" className="inline-flex size-6 shrink-0 items-center justify-center text-muted/70">
                  <DocGlyph />
                </span>
              )}

              <NavigationLink
                href={paths.doc(slug, node.doc.id)}
                onClick={() => onSelectDoc(node.doc.id)}
                className="flex min-w-0 flex-1 items-center gap-1.5 py-1.5 text-control no-underline!"
              >
                {displayDocIcon(node.doc.icon) && (
                  <span aria-hidden="true" className="shrink-0">{displayDocIcon(node.doc.icon)}</span>
                )}
                <span className="min-w-0 flex-1 truncate">{node.doc.title}</span>
                {node.doc.archivedAt && (
                  <Badge tone="neutral">{t("docArchivedBadge")}</Badge>
                )}
                <span className="shrink-0 font-mono text-dense text-muted">
                  {t("docRevisionBadge", { revision: node.doc.revision })}
                </span>
              </NavigationLink>

              <IconButton
                size="sm"
                aria-label={t("docsNewSubDocNamed", { title: node.doc.title })}
                title={t("docsNewSubDoc")}
                onClick={() => onCreateSubDoc(node.doc)}
                className="size-6! shrink-0 opacity-75 group-hover:opacity-100 focus-visible:opacity-100"
              >
                <PlusIcon />
              </IconButton>
            </div>

            {hasChildren && !isCollapsed && (
              <TreeBranch
                nodes={node.children}
                slug={slug}
                activeDocId={activeDocId}
                collapsedIds={collapsedIds}
                onToggleCollapse={onToggleCollapse}
                onSelectDoc={onSelectDoc}
                onCreateSubDoc={onCreateSubDoc}
              />
            )}
          </li>
        );
      })}
    </ul>
  );
}

export function DocTreeSidebar({
  slug,
  docs,
  projects,
  activeDocId,
  projectFilter,
  includeArchived,
  onChangeProjectFilter,
  onChangeIncludeArchived,
  onSelectDoc,
  onCreateRootDoc,
  onCreateSubDoc,
}: {
  slug: string;
  docs: readonly DocSummary[];
  projects: readonly ProjectListItem[];
  activeDocId?: string;
  projectFilter: string;
  includeArchived: boolean;
  onChangeProjectFilter: (projectId: string) => void;
  onChangeIncludeArchived: (include: boolean) => void;
  onSelectDoc: (docId: string) => void;
  onCreateRootDoc: () => void;
  onCreateSubDoc: (parent: DocSummary) => void;
}) {
  const [searchQuery, setSearchQuery] = useState("");
  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());

  const filteredDocs = useMemo(() => {
    const query = searchQuery.trim().toLowerCase();
    if (!query) return docs;
    return docs.filter((doc) => doc.title.toLowerCase().includes(query));
  }, [docs, searchQuery]);

  const tree = useMemo(() => buildDocTree(filteredDocs), [filteredDocs]);

  function toggleCollapse(docId: string) {
    setCollapsedIds((prev) => {
      const next = new Set(prev);
      if (next.has(docId)) next.delete(docId);
      else next.add(docId);
      return next;
    });
  }

  return (
    <aside
      aria-label={t("docsSidebarLabel")}
      className="flex min-w-0 flex-col gap-3 rounded-panel border border-divider/80 bg-surface p-3.5 shadow-(--shadow-card)"
    >
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-control font-semibold text-ink">{t("navDocs")}</h2>
        <Button size="sm" onClick={onCreateRootDoc}>
          <PlusIcon />
          {t("docsNewDoc")}
        </Button>
      </div>

      <div className="grid gap-2">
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

        {projects.length > 0 && (
          <Select
            aria-label={t("docProjectLabel")}
            value={projectFilter}
            onChange={(event) => onChangeProjectFilter(event.currentTarget.value)}
            className="h-8 text-caption"
          >
            <option value="">{t("docsProjectFilterAny")}</option>
            {projects.map((project) => (
              <option key={project.id} value={project.id}>
                {project.name}
              </option>
            ))}
          </Select>
        )}

        <label className="inline-flex cursor-pointer items-center gap-2 text-caption text-muted">
          <Checkbox
            checked={includeArchived}
            onChange={(event) => onChangeIncludeArchived(event.currentTarget.checked)}
          />
          <span>{t("docsShowArchived")}</span>
        </label>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto border-t border-divider pt-2">
        {tree.length > 0 ? (
          <TreeBranch
            nodes={tree}
            slug={slug}
            activeDocId={activeDocId}
            collapsedIds={collapsedIds}
            onToggleCollapse={toggleCollapse}
            onSelectDoc={onSelectDoc}
            onCreateSubDoc={onCreateSubDoc}
          />
        ) : (
          <p className="px-2 py-4 text-center text-caption text-muted">{t("docsSelectPrompt")}</p>
        )}
      </div>
    </aside>
  );
}
