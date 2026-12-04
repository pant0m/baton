"use client";

import {
  issueSearchQueryOptions, paths, projectsQueryOptions, skillsQueryOptions, statusesQueryOptions,
  workspaceSearchQueryOptions, type SearchCategory, type SearchResultItem, type ThemePreference,
} from "@baton/core";
import {
  BadgeRibbonIcon, BotIcon, CheckIcon, ChecklistIcon, Icon, InboxIcon, MonitorIcon, MoonIcon, PlusIcon, ProjectBoardIcon,
  SearchIcon, SpeechIcon, SunIcon, TeamIcon, TerminalIcon, useModalDialog,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { t, useLanguage, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useDesktopBridge } from "../platform/desktop-bridge";
import { useNavigation } from "../platform/navigation";
import { useOnboardingGuide } from "../platform/onboarding-guide";
import { useTheme } from "../platform/theme-provider";
import { getSettingsSections } from "../settings/settings-sections";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { useWorkspace } from "../platform/workspace-guard";

const SEARCH_DEBOUNCE_MS = 180;
const ENTITY_LIMIT = 5;
const ISSUE_LIMIT = 8;
const WORKSPACE_SEARCH_LIMIT = 24;

type GroupKey =
  | "actions"
  | "pages"
  | "issues"
  | "comments"
  | "docs"
  | "chats"
  | "projects"
  | "agents"
  | "squads"
  | "skills";

const groupLabels: Record<GroupKey, string> = {
  get actions() { return t("commandGroupActions"); },
  get pages() { return t("commandGroupPages"); },
  get issues() { return t("commandGroupIssues"); },
  get comments() { return t("commandGroupComments"); },
  get docs() { return t("commandGroupDocs"); },
  get chats() { return t("commandGroupChats"); },
  get projects() { return t("commandGroupProjects"); },
  get agents() { return t("commandGroupAgents"); },
  get squads() { return t("commandGroupSquads"); },
  get skills() { return t("commandGroupSkills"); },
};

const SEARCH_CATEGORIES: readonly { value: SearchCategory; labelKey: MessageKey }[] = [
  { value: "all", labelKey: "commandSearchCategoryAll" },
  { value: "issue", labelKey: "commandSearchCategoryIssues" },
  { value: "comment", labelKey: "commandSearchCategoryComments" },
  { value: "doc", labelKey: "commandSearchCategoryDocs" },
  { value: "chat", labelKey: "commandSearchCategoryChats" },
  { value: "project", labelKey: "commandSearchCategoryProjects" },
];

type Command = {
  id: string;
  group: GroupKey;
  label: string;
  icon?: () => ReactNode;
  /** Monospace prefix such as an issue identifier. */
  code?: string;
  detail?: string;
  snippet?: string;
  matchRanges?: ReadonlyArray<readonly [number, number]>;
  current?: boolean;
  run: () => void;
};

type PageEntry = { key: string; label: string; keywords: string; href: (slug: string) => string; icon: () => ReactNode };

function DocsBookIcon() {
  return (
    <Icon>
      <path d="M5.5 4.5A2 2 0 0 1 7.5 2.5h11v17h-11a2 2 0 0 0-2 2v-17Z" />
      <path d="M5.5 19.5h13v2h-11a2 2 0 0 1-2-2Z" />
      <path d="M9 7.5h6M9 11h6" />
    </Icon>
  );
}

function DashboardChartIcon() {
  return (
    <Icon>
      <path d="M4 19.5h16M7.5 16v-5M12 16V7.5M16.5 16v-8" />
    </Icon>
  );
}

const basePageEntries: readonly PageEntry[] = [
  { key: "issues", get label() { return t("issues"); }, keywords: "issues tasks board", href: paths.issues, icon: ChecklistIcon },
  { key: "dashboard", get label() { return t("navDashboard"); }, keywords: "dashboard analytics operations metrics overview", href: paths.dashboard, icon: DashboardChartIcon },
  { key: "inbox", get label() { return t("inboxTitle"); }, get keywords() { return `inbox notifications unread ${t("commandKeywordsInbox")}`; }, href: paths.inbox, icon: InboxIcon },
  { key: "myIssues", get label() { return t("myIssues"); }, get keywords() { return `my issues assigned created ${t("commandKeywordsMyIssues")}`; }, href: paths.myIssues, icon: InboxIcon },
  { key: "myReviews", get label() { return t("myReviews"); }, get keywords() { return `review ${t("commandKeywordsMyReviews")}`; }, href: paths.myReviews, icon: InboxIcon },
  { key: "projects", get label() { return t("projects"); }, keywords: "projects", href: paths.projects, icon: ProjectBoardIcon },
  { key: "docs", get label() { return t("navDocs"); }, get keywords() { return `docs documents wiki knowledge base ${t("commandKeywordsDocs")}`; }, href: paths.docs, icon: DocsBookIcon },
  { key: "chats", get label() { return t("navChats"); }, keywords: "chats conversations messages", href: paths.chats, icon: SpeechIcon },
  { key: "agents", get label() { return t("agents"); }, keywords: "agents bots", href: paths.agents, icon: BotIcon },
  { key: "squads", get label() { return t("squads"); }, keywords: "squads teams", href: paths.squads, icon: TeamIcon },
  { key: "skills", get label() { return t("skills"); }, keywords: "skills", href: paths.skills, icon: BadgeRibbonIcon },
  { key: "runtimes", get label() { return t("runtimes"); }, keywords: "runtimes machines daemons", href: paths.runtimes, icon: TerminalIcon },
];

// Shared terms list every theme; specific ones ("dark", "night") narrow to a single choice.
const themeKeywords = () => `theme appearance ${t("commandKeywordsTheme")}`;
const themeEntries: readonly { value: ThemePreference; label: string; keywords: string; icon: () => ReactNode }[] = [
  { value: "light", get label() { return t("commandSwitchLight"); }, get keywords() { return `${themeKeywords()} light ${t("commandKeywordsLight")}`; }, icon: SunIcon },
  { value: "dark", get label() { return t("commandSwitchDark"); }, get keywords() { return `${themeKeywords()} dark night ${t("commandKeywordsDark")}`; }, icon: MoonIcon },
  { value: "system", get label() { return t("commandSwitchSystem"); }, get keywords() { return `${themeKeywords()} system auto ${t("commandKeywordsSystem")}`; }, icon: MonitorIcon },
];

/** Highlights UTF-8 code-point ranges in `snippet` with `<mark>` elements (never `dangerouslySetInnerHTML`). */
export function renderHighlightedSnippet(
  snippet: string,
  matchRanges: ReadonlyArray<readonly [number, number]>,
): ReactNode {
  if (!snippet) return null;
  if (!matchRanges.length) return snippet;
  const codePoints = Array.from(snippet);
  const len = codePoints.length;
  const clamped = matchRanges
    .map(([rawStart, rawEnd]) => [
      Math.max(0, Math.min(len, rawStart)),
      Math.max(0, Math.min(len, rawEnd)),
    ] as [number, number])
    .filter(([start, end]) => end > start)
    .sort((a, b) => a[0] - b[0] || a[1] - b[1]);

  if (!clamped.length) return snippet;

  const merged: Array<[number, number]> = [];
  for (const [start, end] of clamped) {
    const prev = merged.at(-1);
    if (prev && start <= prev[1]) {
      prev[1] = Math.max(prev[1], end);
    } else {
      merged.push([start, end]);
    }
  }

  const nodes: ReactNode[] = [];
  let cursor = 0;
  for (const [start, end] of merged) {
    if (start > cursor) {
      nodes.push(codePoints.slice(cursor, start).join(""));
    }
    nodes.push(
      <mark key={`${start}-${end}`} className="rounded-xs bg-warning-surface px-0.5 text-ink">
        {codePoints.slice(start, end).join("")}
      </mark>,
    );
    cursor = end;
  }
  if (cursor < len) {
    nodes.push(codePoints.slice(cursor).join(""));
  }
  return nodes;
}

/** Every whitespace-separated term must appear somewhere in the haystack. */
function matches(terms: readonly string[], ...haystack: readonly string[]): boolean {
  const text = haystack.join(" ").toLocaleLowerCase();
  return terms.every(term => text.includes(term));
}

function useDebounced(value: string, delay: number): string {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

function searchItemHref(slug: string, item: SearchResultItem): string {
  switch (item.kind) {
    case "issue":
    case "comment":
      return paths.issue(slug, item.issueIdentifier || item.id);
    case "doc":
      return paths.doc(slug, item.docId ?? item.id);
    case "chat":
      return paths.chat(slug, item.chatId ?? item.id);
    case "project":
      return paths.project(slug, item.projectId ?? item.id);
  }
}

function searchItemGroup(kind: SearchResultItem["kind"]): GroupKey {
  switch (kind) {
    case "issue":
      return "issues";
    case "comment":
      return "comments";
    case "doc":
      return "docs";
    case "chat":
      return "chats";
    case "project":
      return "projects";
  }
}

function searchItemIcon(kind: SearchResultItem["kind"]): () => ReactNode {
  switch (kind) {
    case "issue":
      return ChecklistIcon;
    case "comment":
    case "chat":
      return SpeechIcon;
    case "doc":
      return DocsBookIcon;
    case "project":
      return ProjectBoardIcon;
  }
}

export function CommandPalette({ onClose, onCreateIssue, onOpenQuickChat }: {
  onClose: () => void;
  onCreateIssue: () => void;
  /** Present only inside the app shell, which owns the quick-chat drawer. */
  onOpenQuickChat?: () => void;
}) {
  const language = useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const { push } = useNavigation();
  const { reopen } = useOnboardingGuide();
  const { theme, setTheme } = useTheme();
  const hasDesktop = useDesktopBridge() !== null;
  const pageEntries = useMemo<readonly PageEntry[]>(() => [
    ...basePageEntries,
    ...getSettingsSections(hasDesktop).map(({ key, labelKey, keywords, href, icon }) => ({
      key, label: t(labelKey), keywords, href, icon,
    })),
  ], [hasDesktop, language]);
  const modal = useModalDialog({ onClose });
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState<SearchCategory>("all");
  const [activeIndex, setActiveIndex] = useState(0);

  const trimmed = query.trim();
  const effectiveCategory: SearchCategory = trimmed.length > 0 ? category : "all";
  const debounced = useDebounced(trimmed, SEARCH_DEBOUNCE_MS);
  const terms = trimmed.toLocaleLowerCase().split(/\s+/u).filter(Boolean);

  const workspaceSearch = useQuery({
    ...workspaceSearchQueryOptions(api, workspace.id, {
      q: debounced,
      category: effectiveCategory,
      limit: WORKSPACE_SEARCH_LIMIT,
    }),
    enabled: debounced.length > 0,
    retry: false,
    staleTime: 10_000,
  });
  const issueSearch = useQuery({
    ...issueSearchQueryOptions(api, workspace.id, debounced, ISSUE_LIMIT),
    enabled: debounced.length > 0 && (effectiveCategory === "all" || effectiveCategory === "issue") && workspaceSearch.isError,
    staleTime: 10_000,
  });
  const statuses = useQuery(statusesQueryOptions(api, workspace.id));
  const projects = useQuery(projectsQueryOptions(api, workspace.id));
  const skills = useQuery(skillsQueryOptions(api, workspace.id));
  const agents = useWorkspaceAgents();
  const squads = useWorkspaceSquads();

  useLayoutEffect(() => inputRef.current?.focus(), []);

  const go = (href: string) => () => {
    onClose();
    push(href);
  };

  const createKeywords = `new create issue task ${t("commandKeywordsCreate")}`;
  const quickChatKeywords = `chat quick chat ${t("commandKeywordsQuickChat")}`;
  const guideKeywords = `onboarding guide setup start ${t("commandKeywordsGuide")}`;
  const workspaceKeywords = `workspace create add ${t("commandKeywordsWorkspace")}`;
  const commands: Command[] = [];
  if (effectiveCategory === "all") {
    if (matches(terms, t("issueNew"), createKeywords)) {
      commands.push({ id: "create-issue", group: "actions", label: t("issueNew"), icon: PlusIcon, run: onCreateIssue });
    }
    if (onOpenQuickChat && matches(terms, t("commandOpenQuickChat"), quickChatKeywords)) {
      commands.push({
        id: "open-quick-chat", group: "actions", label: t("commandOpenQuickChat"), icon: SpeechIcon,
        run: () => {
          onClose();
          onOpenQuickChat();
        },
      });
    }
    if (matches(terms, t("commandOpenGuide"), guideKeywords)) {
      commands.push({
        id: "open-guide", group: "actions", label: t("commandOpenGuide"), icon: ChecklistIcon,
        run: () => {
          reopen(workspace.id);
          push(paths.issues(workspace.slug));
          onClose();
        },
      });
    }
    if (matches(terms, t("commandCreateWorkspace"), workspaceKeywords)) {
      commands.push({
        id: "create-workspace", group: "actions", label: t("commandCreateWorkspace"), icon: PlusIcon,
        run: () => {
          push(paths.onboarding());
          onClose();
        },
      });
    }
    for (const entry of themeEntries) {
      if (!matches(terms, entry.label, entry.keywords)) continue;
      commands.push({
        id: `theme-${entry.value}`, group: "actions", label: entry.label, icon: entry.icon, current: theme === entry.value,
        run: () => {
          setTheme(entry.value);
          onClose();
        },
      });
    }
    for (const page of pageEntries) {
      if (!matches(terms, page.label, page.keywords)) continue;
      commands.push({ id: `page-${page.key}`, group: "pages", label: page.label, icon: page.icon, run: go(page.href(workspace.slug)) });
    }
  }

  const querySettled = Boolean(debounced && debounced === trimmed);
  const useFallbackSearch = workspaceSearch.isError;
  const searchingWorkspace = trimmed.length > 0 && (
    debounced !== trimmed
    || workspaceSearch.isFetching
    || (useFallbackSearch && issueSearch.isFetching)
  );

  const statusByKey = new Map(statuses.data?.statuses.map(status => [status.key, status]));
  if (querySettled && workspaceSearch.isSuccess) {
    for (const item of workspaceSearch.data.results) {
      let localizedDetail = item.subtitle?.trim() || undefined;
      if (localizedDetail === "Document") localizedDetail = t("commandSearchCategoryDocs");
      else if (localizedDetail === "Chat") localizedDetail = t("commandSearchCategoryChats");
      else if (localizedDetail === "Project") localizedDetail = t("commandSearchCategoryProjects");
      else if (item.kind === "issue" && localizedDetail?.includes(" · ")) {
        const [prefix, rawStatus] = localizedDetail.split(" · ");
        if (rawStatus) {
          const found = statusByKey.get(rawStatus);
          const statusText = found ? statusLabel(found) : statusKeyLabel(rawStatus);
          localizedDetail = prefix ? `${prefix} · ${statusText}` : statusText;
        }
      }
      commands.push({
        id: `search-${item.kind}-${item.id}`,
        group: searchItemGroup(item.kind),
        label: item.title || item.issueIdentifier || item.id,
        code: item.issueIdentifier || undefined,
        detail: localizedDetail,
        snippet: item.snippet || undefined,
        matchRanges: item.matchRanges,
        icon: searchItemIcon(item.kind),
        run: go(searchItemHref(workspace.slug, item)),
      });
    }
  } else if (querySettled && useFallbackSearch && (effectiveCategory === "all" || effectiveCategory === "issue")) {
    for (const issue of issueSearch.data?.issues ?? []) {
      const status = statusByKey.get(issue.statusKey);
      commands.push({
        id: `issue-${issue.id}`, group: "issues", label: issue.title, code: issue.identifier,
        detail: status ? statusLabel(status) : statusKeyLabel(issue.statusKey),
        run: go(paths.issue(workspace.slug, issue.identifier)),
      });
    }
  }

  if (terms.length > 0 && effectiveCategory === "all") {
    const pick = <T extends { id: string; name: string; description?: string }>(
      group: GroupKey, items: readonly T[] | undefined, href: (slug: string, id: string) => string, icon: () => ReactNode,
    ) => {
      for (const item of (items ?? []).filter(item => matches(terms, item.name, item.description ?? "")).slice(0, ENTITY_LIMIT)) {
        if (commands.some(existing => existing.group === group && existing.id.endsWith(`-${item.id}`))) continue;
        commands.push({
          id: `${group}-${item.id}`, group, label: item.name, detail: item.description || undefined, icon,
          run: go(href(workspace.slug, item.id)),
        });
      }
    };
    if (!workspaceSearch.isSuccess) {
      pick("projects", projects.data?.projects, paths.project, ProjectBoardIcon);
    }
    pick("agents", agents.data?.agents.filter(agent => agent.archivedAt === null), paths.agent, BotIcon);
    pick("squads", squads.data?.squads.filter(squad => squad.archivedAt === null), paths.squad, TeamIcon);
    pick("skills", skills.data?.skills, paths.skill, BadgeRibbonIcon);
  } else if (terms.length > 0 && effectiveCategory === "project" && useFallbackSearch) {
    for (const item of (projects.data?.projects ?? []).filter(p => matches(terms, p.name)).slice(0, ENTITY_LIMIT)) {
      commands.push({
        id: `projects-${item.id}`, group: "projects", label: item.name,
        icon: ProjectBoardIcon, run: go(paths.project(workspace.slug, item.id)),
      });
    }
  }

  const active = commands.length === 0 ? -1 : Math.min(activeIndex, commands.length - 1);
  const optionId = (index: number) => `${listId}-option-${index}`;
  const activeId = active >= 0 ? optionId(active) : undefined;

  useEffect(() => {
    if (activeId) document.getElementById(activeId)?.scrollIntoView?.({ block: "nearest" });
  }, [activeId]);

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (commands.length === 0) return;
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActiveIndex((Math.max(active, 0) + step + commands.length) % commands.length);
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (active >= 0) commands[active]?.run();
    } else if (event.key === "Escape") {
      event.preventDefault();
      onClose();
    }
  }

  const statusGroup: GroupKey = effectiveCategory === "comment"
    ? "comments"
    : effectiveCategory === "doc"
      ? "docs"
      : effectiveCategory === "chat"
        ? "chats"
        : effectiveCategory === "project"
          ? "projects"
          : "issues";

  const groups = (Object.keys(groupLabels) as GroupKey[])
    .map(group => ({ group, items: commands.flatMap((command, index) => command.group === group ? [{ command, index }] : []) }))
    .filter(({ group, items }) => items.length > 0 || (group === statusGroup && searchingWorkspace));

  return (
    <dialog {...modal} aria-label={t("commandPaletteLabel")}
      onClick={event => {
        if (event.target === event.currentTarget) onClose();
      }}
      className="mx-auto mt-[12vh] max-h-[min(36rem,78vh)] w-[calc(100%-2rem)] max-w-xl flex-col overflow-hidden rounded-panel border border-divider
        bg-surface p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex">
      <div className="flex shrink-0 items-center gap-2.5 border-b border-divider px-3.5">
        <span className="text-muted"><SearchIcon /></span>
        <input ref={inputRef} type="text" role="combobox" aria-autocomplete="list" aria-expanded="true"
          aria-controls={listId} aria-activedescendant={activeId} aria-label={t("quickSearch")}
          placeholder={t("quickSearchPlaceholder")} autoFocus autoComplete="off" spellCheck={false}
          value={query} onKeyDown={onKeyDown}
          onChange={event => {
            const nextValue = event.currentTarget.value;
            setQuery(nextValue);
            if (!nextValue.trim()) setCategory("all");
            setActiveIndex(0);
          }}
          className="h-12 min-w-0 flex-1 bg-transparent text-[14.5px] text-ink outline-none placeholder:text-muted" />
        <kbd aria-hidden="true" className="rounded border border-divider bg-surface-subtle px-1.5 py-0.5 font-mono text-[10.5px] leading-none text-muted">
          Esc
        </kbd>
      </div>
      {trimmed.length > 0 && (
        <div role="group" aria-label={t("commandSearchFilterLabel")}
          className="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-divider bg-surface-subtle/30 px-3.5 py-2">
          {SEARCH_CATEGORIES.map(entry => {
            const selected = effectiveCategory === entry.value;
            return (
              <button
                key={entry.value}
                type="button"
                aria-pressed={selected}
                onMouseDown={event => event.preventDefault()}
                onClick={() => {
                  setCategory(entry.value);
                  setActiveIndex(0);
                }}
                className={`cursor-pointer rounded-full px-2.5 py-0.5 text-caption font-medium transition-colors ${
                  selected
                    ? "bg-action text-white"
                    : "border border-divider bg-surface text-muted hover:text-ink"
                }`}
              >
                {t(entry.labelKey)}
              </button>
            );
          })}
        </div>
      )}
      <div id={listId} role="listbox" aria-label={t("commandPaletteLabel")} className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {groups.map(({ group, items }) => {
          const headingId = `${listId}-${group}`;
          return (
            <div key={group} role="group" aria-labelledby={headingId} className="pb-1 not-first:pt-1">
              <p id={headingId} className="px-2.5 pt-1.5 pb-1 text-dense font-medium tracking-wide text-muted uppercase">
                {groupLabels[group]}
              </p>
              {items.map(({ command, index }) => (
                <CommandRow key={command.id} id={optionId(index)} command={command} selected={index === active}
                  onHover={() => { if (index !== active) setActiveIndex(index); }} />
              ))}
              {group === statusGroup && searchingWorkspace && items.length === 0 && (
                <p role="status" className="px-2.5 py-1.5 text-caption text-muted">{t("commandSearching")}</p>
              )}
            </div>
          );
        })}
        {commands.length === 0 && !searchingWorkspace && (
          <p className="px-4 py-8 text-center text-caption text-muted">{t("commandEmpty")}</p>
        )}
      </div>
      <div className="flex shrink-0 items-center justify-between gap-3 border-t border-divider bg-surface-subtle/50 px-3.5 py-2 text-[11.5px] text-muted">
        <span>{t("commandHint")}</span>
        {searchingWorkspace && commands.length > 0 && (
          <span role="status">{t("commandSearching")}</span>
        )}
      </div>
    </dialog>
  );
}

function CommandRow({ id, command, selected, onHover }: {
  id: string;
  command: Command;
  selected: boolean;
  onHover: () => void;
}) {
  const { icon: Glyph, code, label, detail, snippet, matchRanges, current, run } = command;
  return (
    <div id={id} role="option" aria-selected={selected} tabIndex={-1}
      title={code ? `${t("commandOpenIssue")} ${code}` : undefined}
      // Keep focus in the search field so keyboard navigation continues after pointer use.
      onMouseDown={event => event.preventDefault()}
      onMouseMove={onHover} onClick={run}
      className={`grid min-h-9 cursor-pointer gap-0.5 rounded-control px-2.5 py-1.5 text-[13.5px] transition-colors ${
        selected ? "bg-surface-subtle text-ink" : "text-ink/90"}`}>
      <div className="flex min-w-0 items-center gap-2.5">
        {Glyph && <span className={selected ? "text-ink" : "text-muted"}><Glyph /></span>}
        {code && <span className="shrink-0 font-mono text-caption text-muted">{code}</span>}
        <span className="min-w-0 flex-1 truncate">{label}</span>
        {detail && <span className="max-w-[45%] shrink-0 truncate text-caption text-muted">{detail}</span>}
        {current && (
          <span aria-hidden="true" title={t("commandActiveTheme")} className="flex items-center gap-1 text-[11.5px] text-muted">
            <CheckIcon />
            {t("commandActiveTheme")}
          </span>
        )}
      </div>
      {snippet && (
        <p className="truncate pl-6 text-caption text-muted">
          {renderHighlightedSnippet(snippet, matchRanges ?? [])}
        </p>
      )}
    </div>
  );
}
