"use client";

import {
  issueSearchQueryOptions, paths, projectsQueryOptions, skillsQueryOptions, statusesQueryOptions, type ThemePreference,
} from "@baton/core";
import {
  BadgeRibbonIcon, BotIcon, CheckIcon, ChecklistIcon, Icon, InboxIcon, MonitorIcon, MoonIcon, PlusIcon, ProjectBoardIcon,
  SearchIcon, SpeechIcon, SunIcon, TeamIcon, TerminalIcon, useModalDialog,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { t } from "../i18n";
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

type GroupKey = "actions" | "pages" | "issues" | "projects" | "agents" | "squads" | "skills";

const groupLabels: Record<GroupKey, string> = {
  actions: t("commandGroupActions"),
  pages: t("commandGroupPages"),
  issues: t("commandGroupIssues"),
  projects: t("commandGroupProjects"),
  agents: t("commandGroupAgents"),
  squads: t("commandGroupSquads"),
  skills: t("commandGroupSkills"),
};

type Command = {
  id: string;
  group: GroupKey;
  label: string;
  icon?: () => ReactNode;
  /** Monospace prefix such as an issue identifier. */
  code?: string;
  detail?: string;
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

const basePageEntries: readonly PageEntry[] = [
  { key: "issues", label: t("issues"), keywords: "issues tasks board", href: paths.issues, icon: ChecklistIcon },
  { key: "inbox", label: t("inboxTitle"), keywords: `inbox notifications unread ${t("commandKeywordsInbox")}`, href: paths.inbox, icon: InboxIcon },
  { key: "myIssues", label: t("myIssues"), keywords: `my issues assigned created ${t("commandKeywordsMyIssues")}`, href: paths.myIssues, icon: InboxIcon },
  { key: "myReviews", label: t("myReviews"), keywords: `review ${t("commandKeywordsMyReviews")}`, href: paths.myReviews, icon: InboxIcon },
  { key: "projects", label: t("projects"), keywords: "projects", href: paths.projects, icon: ProjectBoardIcon },
  { key: "docs", label: t("navDocs"), keywords: `docs documents wiki knowledge base ${t("commandKeywordsDocs")}`, href: paths.docs, icon: DocsBookIcon },
  { key: "chats", label: t("navChats"), keywords: "chats conversations messages", href: paths.chats, icon: SpeechIcon },
  { key: "agents", label: t("agents"), keywords: "agents bots", href: paths.agents, icon: BotIcon },
  { key: "squads", label: t("squads"), keywords: "squads teams", href: paths.squads, icon: TeamIcon },
  { key: "skills", label: t("skills"), keywords: "skills", href: paths.skills, icon: BadgeRibbonIcon },
  { key: "runtimes", label: t("runtimes"), keywords: "runtimes machines daemons", href: paths.runtimes, icon: TerminalIcon },
];

// Shared terms list every theme; specific ones ("dark", "night") narrow to a single choice.
const themeKeywords = `theme appearance ${t("commandKeywordsTheme")}`;
const themeEntries: readonly { value: ThemePreference; label: string; keywords: string; icon: () => ReactNode }[] = [
  { value: "light", label: t("commandSwitchLight"), keywords: `${themeKeywords} light ${t("commandKeywordsLight")}`, icon: SunIcon },
  { value: "dark", label: t("commandSwitchDark"), keywords: `${themeKeywords} dark night ${t("commandKeywordsDark")}`, icon: MoonIcon },
  { value: "system", label: t("commandSwitchSystem"), keywords: `${themeKeywords} system auto ${t("commandKeywordsSystem")}`, icon: MonitorIcon },
];
const createKeywords = `new create issue task ${t("commandKeywordsCreate")}`;
const quickChatKeywords = `chat quick chat ${t("commandKeywordsQuickChat")}`;
const guideKeywords = `onboarding guide setup start ${t("commandKeywordsGuide")}`;
const workspaceKeywords = `workspace create add ${t("commandKeywordsWorkspace")}`;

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

export function CommandPalette({ onClose, onCreateIssue, onOpenQuickChat }: {
  onClose: () => void;
  onCreateIssue: () => void;
  /** Present only inside the app shell, which owns the quick-chat drawer. */
  onOpenQuickChat?: () => void;
}) {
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
  ], [hasDesktop]);
  const modal = useModalDialog({ onClose });
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);

  const trimmed = query.trim();
  const debounced = useDebounced(trimmed, SEARCH_DEBOUNCE_MS);
  const terms = trimmed.toLocaleLowerCase().split(/\s+/u).filter(Boolean);

  const issueSearch = useQuery({
    ...issueSearchQueryOptions(api, workspace.id, debounced, ISSUE_LIMIT),
    enabled: debounced.length > 0,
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

  const commands: Command[] = [];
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

  // Issue results only count once the request matches the text currently typed.
  const issueResults = debounced && debounced === trimmed ? issueSearch.data?.issues ?? [] : [];
  const searchingIssues = trimmed.length > 0 && (debounced !== trimmed || issueSearch.isFetching);
  const statusByKey = new Map(statuses.data?.statuses.map(status => [status.key, status]));
  for (const issue of issueResults) {
    const status = statusByKey.get(issue.statusKey);
    commands.push({
      id: `issue-${issue.id}`, group: "issues", label: issue.title, code: issue.identifier,
      detail: status ? statusLabel(status) : statusKeyLabel(issue.statusKey),
      run: go(paths.issue(workspace.slug, issue.identifier)),
    });
  }

  if (terms.length > 0) {
    const pick = <T extends { id: string; name: string; description?: string }>(
      group: GroupKey, items: readonly T[] | undefined, href: (slug: string, id: string) => string, icon: () => ReactNode,
    ) => {
      for (const item of (items ?? []).filter(item => matches(terms, item.name, item.description ?? "")).slice(0, ENTITY_LIMIT)) {
        commands.push({
          id: `${group}-${item.id}`, group, label: item.name, detail: item.description || undefined, icon,
          run: go(href(workspace.slug, item.id)),
        });
      }
    };
    pick("projects", projects.data?.projects, paths.project, ProjectBoardIcon);
    pick("agents", agents.data?.agents.filter(agent => agent.archivedAt === null), paths.agent, BotIcon);
    pick("squads", squads.data?.squads.filter(squad => squad.archivedAt === null), paths.squad, TeamIcon);
    pick("skills", skills.data?.skills, paths.skill, BadgeRibbonIcon);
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

  const groups = (Object.keys(groupLabels) as GroupKey[])
    .map(group => ({ group, items: commands.flatMap((command, index) => command.group === group ? [{ command, index }] : []) }))
    .filter(({ group, items }) => items.length > 0 || (group === "issues" && searchingIssues));

  return (
    <dialog {...modal} aria-label={t("commandPaletteLabel")}
      onClick={event => {
        if (event.target === event.currentTarget) onClose();
      }}
      className="mx-auto mt-[12vh] max-h-[min(34rem,76vh)] w-[calc(100%-2rem)] max-w-xl flex-col overflow-hidden rounded-panel border border-divider
        bg-surface p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex">
      <div className="flex shrink-0 items-center gap-2.5 border-b border-divider px-3.5">
        <span className="text-muted"><SearchIcon /></span>
        <input ref={inputRef} type="text" role="combobox" aria-autocomplete="list" aria-expanded="true"
          aria-controls={listId} aria-activedescendant={activeId} aria-label={t("quickSearch")}
          placeholder={t("quickSearchPlaceholder")} autoFocus autoComplete="off" spellCheck={false}
          value={query} onKeyDown={onKeyDown}
          onChange={event => {
            setQuery(event.currentTarget.value);
            setActiveIndex(0);
          }}
          className="h-12 min-w-0 flex-1 bg-transparent text-[14.5px] text-ink outline-none placeholder:text-muted" />
        <kbd aria-hidden="true" className="rounded border border-divider bg-surface-subtle px-1.5 py-0.5 font-mono text-[10.5px] leading-none text-muted">
          Esc
        </kbd>
      </div>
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
              {group === "issues" && searchingIssues && items.length === 0 && (
                <p role="status" className="px-2.5 py-1.5 text-caption text-muted">{t("commandSearching")}</p>
              )}
            </div>
          );
        })}
        {commands.length === 0 && !searchingIssues && (
          <p className="px-4 py-8 text-center text-caption text-muted">{t("commandEmpty")}</p>
        )}
      </div>
      <div className="flex shrink-0 items-center justify-between gap-3 border-t border-divider bg-surface-subtle/50 px-3.5 py-2 text-[11.5px] text-muted">
        <span>{t("commandHint")}</span>
        {searchingIssues && commands.some(command => command.group === "issues") && (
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
  const { icon: Glyph, code, label, detail, current, run } = command;
  return (
    <div id={id} role="option" aria-selected={selected} tabIndex={-1}
      title={code ? `${t("commandOpenIssue")} ${code}` : undefined}
      // Keep focus in the search field so keyboard navigation continues after pointer use.
      onMouseDown={event => event.preventDefault()}
      onMouseMove={onHover} onClick={run}
      className={`flex min-h-9 cursor-pointer items-center gap-2.5 rounded-control px-2.5 py-1.5 text-[13.5px] transition-colors ${
        selected ? "bg-surface-subtle text-ink" : "text-ink/90"}`}>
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
  );
}
