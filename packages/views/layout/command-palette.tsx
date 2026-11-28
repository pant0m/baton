"use client";

import {
  paths, projectsQueryOptions, skillsQueryOptions, statusesQueryOptions, type ThemePreference,
} from "@baton/core";
import {
  BadgeRibbonIcon, BarChartIcon, BotIcon, CheckIcon, ChecklistIcon, ConnectorIcon, FlowchartIcon, InboxIcon, KeyIcon,
  MonitorIcon, MoonIcon, PaletteIcon, PlusIcon, ProjectBoardIcon, SearchIcon, SlidersIcon, SpeechIcon, StatusListIcon,
  SunIcon, TagIcon, TeamIcon, TerminalIcon, UserIcon,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { useWorkspaceAgents, useWorkspaceSquads } from "../agents/actor-options";
import { t, tSquads } from "../i18n";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { useTheme } from "../platform/theme-provider";
import { statusKeyLabel, statusLabel } from "../status-label";
import { useWorkspace } from "./workspace-guard";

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

const settingsKeywords = "settings 设置";
const pageEntries: readonly PageEntry[] = [
  { key: "issues", label: t("issues"), keywords: "issues tasks board", href: paths.issues, icon: ChecklistIcon },
  { key: "myIssues", label: t("myIssues"), keywords: "my issues assigned created inbox 我的 指派 创建", href: paths.myIssues, icon: InboxIcon },
  { key: "myReviews", label: t("myReviews"), keywords: "review 审核 验收", href: paths.myReviews, icon: InboxIcon },
  { key: "projects", label: t("projects"), keywords: "projects", href: paths.projects, icon: ProjectBoardIcon },
  { key: "chats", label: tSquads("navChats"), keywords: "chats conversations messages", href: paths.chats, icon: SpeechIcon },
  { key: "agents", label: t("agents"), keywords: "agents bots", href: paths.agents, icon: BotIcon },
  { key: "squads", label: tSquads("squads"), keywords: "squads teams", href: paths.squads, icon: TeamIcon },
  { key: "skills", label: t("skills"), keywords: "skills", href: paths.skills, icon: BadgeRibbonIcon },
  { key: "runtimes", label: t("runtimes"), keywords: "runtimes machines daemons", href: paths.runtimes, icon: TerminalIcon },
  { key: "general", label: t("settingsGeneral"), keywords: `general workspace name 工作区 ${settingsKeywords}`, href: paths.settingsGeneral, icon: SlidersIcon },
  { key: "labels", label: t("labels"), keywords: `labels tags ${settingsKeywords}`, href: paths.settingsLabels, icon: TagIcon },
  { key: "profile", label: t("settingsProfile"), keywords: `profile account name 姓名 ${settingsKeywords}`, href: paths.settingsProfile, icon: UserIcon },
  { key: "usage", label: t("usage"), keywords: `usage analytics cost ${settingsKeywords}`, href: paths.settingsUsage, icon: BarChartIcon },
  { key: "appearance", label: t("appearance"), keywords: `appearance theme ${settingsKeywords}`, href: paths.settingsAppearance, icon: PaletteIcon },
  { key: "statuses", label: t("statuses"), keywords: `statuses ${settingsKeywords}`, href: paths.settingsStatuses, icon: StatusListIcon },
  { key: "workflows", label: t("workflows"), keywords: `workflows ${settingsKeywords}`, href: paths.settingsWorkflows, icon: FlowchartIcon },
  { key: "mcp", label: t("mcpSettings"), keywords: `mcp servers connectors ${settingsKeywords}`, href: paths.mcpSettings, icon: ConnectorIcon },
  { key: "tokens", label: t("tokens"), keywords: `tokens api keys ${settingsKeywords}`, href: paths.settingsTokens, icon: KeyIcon },
];

// Shared terms list every theme; specific ones ("dark", "深色") narrow to a single choice.
const themeKeywords = "theme appearance 主题 外观";
const themeEntries: readonly { value: ThemePreference; label: string; keywords: string; icon: () => ReactNode }[] = [
  { value: "light", label: t("commandSwitchLight"), keywords: `${themeKeywords} light 浅色 亮色`, icon: SunIcon },
  { value: "dark", label: t("commandSwitchDark"), keywords: `${themeKeywords} dark night 深色 暗色 夜间`, icon: MoonIcon },
  { value: "system", label: t("commandSwitchSystem"), keywords: `${themeKeywords} system auto 系统 自动`, icon: MonitorIcon },
];
const createKeywords = "new create issue task 新建 任务";
const quickChatKeywords = "chat quick chat 对话 快捷对话";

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
  const { theme, setTheme } = useTheme();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);

  const trimmed = query.trim();
  const debounced = useDebounced(trimmed, SEARCH_DEBOUNCE_MS);
  const terms = trimmed.toLocaleLowerCase().split(/\s+/u).filter(Boolean);

  const issueSearch = useQuery({
    queryKey: ["command-palette", "issues", workspace.id, debounced],
    queryFn: () => api.listIssues({ q: debounced, limit: ISSUE_LIMIT }),
    enabled: debounced.length > 0,
    staleTime: 10_000,
  });
  const statuses = useQuery(statusesQueryOptions(api, workspace.id));
  const projects = useQuery(projectsQueryOptions(api, workspace.id));
  const skills = useQuery(skillsQueryOptions(api, workspace.id));
  const agents = useWorkspaceAgents();
  const squads = useWorkspaceSquads();

  useLayoutEffect(() => {
    const dialog = dialogRef.current;
    dialog?.showModal();
    inputRef.current?.focus();
    return () => dialog?.close();
  }, []);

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
    <dialog ref={dialogRef} aria-label={t("commandPaletteLabel")}
      onCancel={event => {
        event.preventDefault();
        onClose();
      }}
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
              <p id={headingId} className="px-2.5 pt-1.5 pb-1 text-[11px] font-medium tracking-wide text-muted uppercase">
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
      {code && <span className="shrink-0 font-mono text-[12px] text-muted">{code}</span>}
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
