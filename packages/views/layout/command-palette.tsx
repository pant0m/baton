"use client";

import {
  autopilotsQueryOptions, inboxCountQueryOptions, issueQueryOptions, issueSearchQueryOptions,
  membersQueryOptions, paths, pinsQueryOptions, projectQueryOptions, projectsQueryOptions,
  savedIssueViewsQueryOptions, skillsQueryOptions, statusesQueryOptions, useCreatePinMutation,
  useDeletePinMutation, useMarkAllInboxReadMutation, useSetIssueSubscribedMutation,
  workspaceSearchQueryOptions, type IssueDetail, type Project, type SearchCategory,
  type SearchResultItem, type ThemePreference,
} from "@baton/core";
import {
  Badge, BadgeRibbonIcon, BotIcon, Callout, CheckIcon, ChecklistIcon, Icon, InboxIcon,
  MonitorIcon, MoonIcon, PlusIcon, ProjectBoardIcon, SearchIcon, SpeechIcon, SunIcon,
  TeamIcon, TerminalIcon, useCopy, useModalDialog,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import {
  useEffect, useId, useLayoutEffect, useMemo, useRef, useState,
  type KeyboardEvent, type MouseEvent, type ReactNode,
} from "react";
import { t, useLanguage, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useRecentWorkPages, workPageFromPath } from "../platform/current-work-page";
import { useDesktopBridge, usePublicServerUrl } from "../platform/desktop-bridge";
import { useNavigation } from "../platform/navigation";
import { useOnboardingGuide } from "../platform/onboarding-guide";
import { useTheme } from "../platform/theme-provider";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { getSettingsSections } from "../settings/settings-sections";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { useOptionalIssueView } from "../shared/issue-view-provider";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { CommandPaletteFooter } from "./command-palette-footer";
import {
  findHighlightRanges, isExactWorkspaceIdentifier, parseSearchScope,
  partitionCancelled, scoreRow, scoreText, type SearchScope,
} from "./command-palette-matching";
import {
  PROJECT_STATUSES, SubpageCheckmark, subpageTitle, useSubpageOptions, type CommandPaletteSubpage,
} from "./command-palette-subpages";

export type { CommandPaletteSubpage } from "./command-palette-subpages";

const SEARCH_DEBOUNCE_MS = 180;
const ENTITY_LIMIT = 5;
const ISSUE_LIMIT = 8;
const WORKSPACE_SEARCH_LIMIT = 24;

type GroupKey =
  | "context"
  | "recent"
  | "actions"
  | "pages"
  | "issues"
  | "comments"
  | "docs"
  | "chats"
  | "projects"
  | "views"
  | "members"
  | "agents"
  | "squads"
  | "autopilots"
  | "skills"
  | "workspaces";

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
  hasSubpage?: boolean;
  /** Target URL when this item can be opened in a new browser tab with Cmd/Ctrl+Enter. */
  href?: string;
  score?: number;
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

function UserPersonIcon() {
  return (
    <Icon>
      <circle cx="12" cy="8" r="4" />
      <path d="M4.5 20a7.5 7.5 0 0 1 15 0" />
    </Icon>
  );
}

function LayersIcon() {
  return (
    <Icon>
      <path d="m12 3 9 4.5-9 4.5-9-4.5L12 3Z" />
      <path d="m3 12 9 4.5 9-4.5M3 16.5 12 21l9-4.5" />
    </Icon>
  );
}

function BoltIcon() {
  return (
    <Icon>
      <path d="M13 2 4.5 13.5h6.5L10 22l9.5-12H13l0-8Z" />
    </Icon>
  );
}

/** The pages a guest may open; the rest belong to members (chats, the workforce, dashboards and saved views). */
const guestPageKeys: ReadonlySet<string> = new Set(["issues", "inbox", "myIssues", "projects", "docs"]);

const basePageEntries: readonly PageEntry[] = [
  { key: "issues", get label() { return t("issues"); }, keywords: "issues tasks board", href: paths.issues, icon: ChecklistIcon },
  { key: "dashboard", get label() { return t("navDashboard"); }, keywords: "dashboard analytics operations metrics overview", href: paths.dashboard, icon: DashboardChartIcon },
  { key: "inbox", get label() { return t("inboxTitle"); }, get keywords() { return `inbox notifications unread ${t("commandKeywordsInbox")}`; }, href: paths.inbox, icon: InboxIcon },
  { key: "myIssues", get label() { return t("myIssues"); }, get keywords() { return `my issues assigned created ${t("commandKeywordsMyIssues")}`; }, href: paths.myIssues, icon: InboxIcon },
  { key: "myReviews", get label() { return t("myReviews"); }, get keywords() { return `review ${t("commandKeywordsMyReviews")}`; }, href: paths.myReviews, icon: InboxIcon },
  { key: "views", get label() { return t("navAllViews"); }, get keywords() { return `views saved filters ${t("commandGroupViews")}`; }, href: paths.views, icon: LayersIcon },
  { key: "projects", get label() { return t("projects"); }, keywords: "projects", href: paths.projects, icon: ProjectBoardIcon },
  { key: "docs", get label() { return t("navDocs"); }, get keywords() { return `docs documents wiki knowledge base ${t("commandKeywordsDocs")}`; }, href: paths.docs, icon: DocsBookIcon },
  { key: "chats", get label() { return t("navChats"); }, keywords: "chats conversations messages", href: paths.chats, icon: SpeechIcon },
  { key: "agents", get label() { return t("agents"); }, keywords: "agents bots", href: paths.agents, icon: BotIcon },
  { key: "squads", get label() { return t("squads"); }, keywords: "squads teams", href: paths.squads, icon: TeamIcon },
  { key: "skills", get label() { return t("skills"); }, keywords: "skills", href: paths.skills, icon: BadgeRibbonIcon },
  { key: "runtimes", get label() { return t("runtimes"); }, keywords: "runtimes machines daemons", href: paths.runtimes, icon: TerminalIcon },
];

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

function HighlightedText({ text, query }: { text: string; query: string }) {
  if (!query) return text;
  const ranges = findHighlightRanges(text, query);
  if (!ranges.length) return text;
  return <>{renderHighlightedSnippet(text, ranges)}</>;
}

/** Every whitespace-separated term must appear somewhere in the haystack. */
function matchesAnyTerm(terms: readonly string[], ...haystack: readonly string[]): boolean {
  if (!terms.length) return true;
  const text = haystack.join(" ").toLocaleLowerCase();
  return terms.every(term => text.includes(term));
}

function useDebounced(value: string, delay: number): string {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    if (delay <= 0) {
      setDebounced(value);
      return;
    }
    const timer = setTimeout(() => setDebounced(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

function searchItemHref(slug: string, item: SearchResultItem, currentIssueHref?: string): string {
  switch (item.kind) {
    case "issue":
      return paths.issue(slug, item.issueIdentifier || item.id);
    case "comment":
      return item.issueIdentifier
        ? `${currentIssueHref ?? paths.issue(slug, item.issueIdentifier)}#comment-${encodeURIComponent(item.id)}`
        : paths.issue(slug, item.id);
    case "doc":
      return paths.doc(slug, item.docId ?? item.id);
    case "chat":
      return paths.chat(slug, item.chatId ?? item.id);
    case "project":
      return paths.project(slug, item.projectId ?? item.id);
  }
}

function searchSnippet(item: SearchResultItem, label: string): string | undefined {
  const normalize = (text: string) => text.trim().replace(/\s+/gu, " ");
  const snippet = normalize(item.snippet);
  if (!snippet || snippet === normalize(label)) return undefined;
  if (item.issueIdentifier && snippet === normalize(`${item.issueIdentifier} ${label}`)) return undefined;
  return item.snippet;
}

function searchItemGroup(kind: SearchResultItem["kind"]): GroupKey {
  switch (kind) {
    case "issue": return "issues";
    case "comment": return "comments";
    case "doc": return "docs";
    case "chat": return "chats";
    case "project": return "projects";
  }
}

function searchItemIcon(kind: SearchResultItem["kind"]): () => ReactNode {
  switch (kind) {
    case "issue": return ChecklistIcon;
    case "comment":
    case "chat": return SpeechIcon;
    case "doc": return DocsBookIcon;
    case "project": return ProjectBoardIcon;
  }
}

function scopeBadgeLabel(scope: SearchScope): string | null {
  switch (scope) {
    case "commands": return t("commandScopeCommands");
    case "issues": return t("commandScopeIssues");
    case "people": return t("commandScopePeople");
    default: return null;
  }
}

function openHrefInNewTab(href: string) {
  window.open(href, "_blank", "noopener,noreferrer");
}

export function CommandPalette({ onClose, onCreateIssue, onOpenQuickChat, initialPage }: {
  onClose: () => void;
  onCreateIssue: () => void;
  /** Present only inside the app shell, which owns the quick-chat drawer. */
  onOpenQuickChat?: () => void;
  /** Optional subpage to open directly (e.g. from issue detail single-key shortcuts). */
  initialPage?: CommandPaletteSubpage;
}) {
  const language = useLanguage();
  const api = useApi();
  const { me } = useAuth();
  const workspace = useWorkspace();
  const guest = useIsGuest();
  const { pathname, search, push } = useNavigation();
  const { reopen } = useOnboardingGuide();
  const { theme, setTheme } = useTheme();
  const hasDesktop = useDesktopBridge() !== null;
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const issueView = useOptionalIssueView(workspace.id);

  const pageEntries = useMemo<readonly PageEntry[]>(() => [
    ...basePageEntries.filter(entry => !guest || guestPageKeys.has(entry.key)),
    ...getSettingsSections(hasDesktop, guest).map(({ key, labelKey, keywords, href, icon }) => ({
      key, label: t(labelKey), keywords, href, icon,
    })),
  ], [hasDesktop, guest, language]);

  const modal = useModalDialog({ onClose });
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState<SearchCategory>("all");
  const [activeIndex, setActiveIndex] = useState(0);
  const [subpage, setSubpage] = useState<CommandPaletteSubpage | null>(initialPage ?? null);
  const [actionError, setActionError] = useState<string>();

  // Detect active issue or project route for contextual commands and recent items.
  const currentRef = useMemo(() => workPageFromPath(pathname, workspace.slug), [pathname, workspace.slug]);
  const currentIssueQuery = useQuery({
    ...issueQueryOptions(api, workspace.id, currentRef?.id ?? ""),
    enabled: currentRef?.type === "issue",
    retry: false,
  });
  const currentProjectQuery = useQuery({
    ...projectQueryOptions(api, workspace.id, currentRef?.id ?? ""),
    enabled: currentRef?.type === "project",
    retry: false,
  });
  const currentIssue: IssueDetail | undefined = currentRef?.type === "issue" ? currentIssueQuery.data : undefined;
  const currentIssueIdentifier = currentRef?.type === "issue" ? currentIssue?.identifier ?? currentRef.id.toUpperCase() : undefined;
  const currentProject: Project | undefined = currentRef?.type === "project" ? currentProjectQuery.data : undefined;

  const { scope, text: searchText } = subpage ? { scope: "all" as SearchScope, text: query.trim() } : parseSearchScope(query);
  const trimmed = query.trim();
  const effectiveCategory: SearchCategory = scope === "issues"
    ? "issue"
    : scope === "all" && trimmed.length > 0
      ? category
      : "all";
  const serverQueryEnabled = !subpage && (scope === "all" || scope === "issues") && searchText.length > 0;
  const debounceMs = isExactWorkspaceIdentifier(searchText, workspace.issuePrefix) ? 0 : SEARCH_DEBOUNCE_MS;
  const debounced = useDebounced(serverQueryEnabled ? searchText : "", debounceMs);
  const terms = searchText.toLocaleLowerCase().split(/\s+/u).filter(Boolean);

  const workspaceSearch = useQuery({
    ...workspaceSearchQueryOptions(api, workspace.id, {
      q: debounced,
      category: effectiveCategory,
      limit: WORKSPACE_SEARCH_LIMIT,
    }),
    enabled: serverQueryEnabled && debounced.length > 0,
    retry: false,
    staleTime: 10_000,
  });
  const issueSearch = useQuery({
    ...issueSearchQueryOptions(api, workspace.id, debounced, ISSUE_LIMIT),
    enabled: serverQueryEnabled && debounced.length > 0 && (effectiveCategory === "all" || effectiveCategory === "issue") && workspaceSearch.isError,
    staleTime: 10_000,
  });

  const statuses = useQuery({ ...statusesQueryOptions(api, workspace.id), retry: false });
  const projects = useQuery({ ...projectsQueryOptions(api, workspace.id), retry: false });
  const skills = useQuery({ ...skillsQueryOptions(api, workspace.id), enabled: !guest, retry: false });
  const agents = useWorkspaceAgents(!guest);
  const squads = useWorkspaceSquads(!guest);

  const needsPeopleLookup = !guest && !subpage && (scope === "people" || (scope === "all" && searchText.length > 0));
  const membersQuery = useQuery({
    ...membersQueryOptions(api, workspace.id),
    enabled: needsPeopleLookup,
    retry: false,
  });
  const viewsQuery = useQuery({
    ...savedIssueViewsQueryOptions(api, workspace.id),
    enabled: !guest && !subpage && scope === "all" && searchText.length > 0,
    retry: false,
  });
  const autopilotsQuery = useQuery({
    ...autopilotsQueryOptions(api, workspace.id),
    enabled: !guest && !subpage && scope === "all" && searchText.length > 0,
    retry: false,
  });
  const pinsQuery = useQuery({
    ...pinsQueryOptions(api, workspace.id),
    enabled: Boolean(currentIssue || currentProject),
    retry: false,
  });
  const inboxQuery = useQuery({
    ...inboxCountQueryOptions(api, workspace.id),
    enabled: !subpage && scope !== "issues" && scope !== "people",
    retry: false,
  });

  const recentPages = useRecentWorkPages(me.user.id, !subpage && !trimmed, currentRef);
  const createPin = useCreatePinMutation(api, workspace.id);
  const deletePin = useDeletePinMutation(api, workspace.id);
  const setSubscribed = useSetIssueSubscribedMutation(api, workspace.id);
  const markAllInboxRead = useMarkAllInboxReadMutation(api, workspace.id);

  const subpageState = useSubpageOptions({
    page: subpage,
    query,
    issue: currentIssue,
    project: currentProject,
    onDone: onClose,
    onError: setActionError,
  });

  useLayoutEffect(() => inputRef.current?.focus(), [subpage]);

  const go = (href: string) => () => {
    onClose();
    push(href);
    if (href.includes("#") && typeof window !== "undefined") {
      // SPA pushes don't emit hashchange, and the web router may commit the URL after this handler.
      window.dispatchEvent(new HashChangeEvent("hashchange", { newURL: new URL(href, window.location.href).href }));
    }
  };

  const enterSubpage = (next: CommandPaletteSubpage) => () => {
    setActionError(undefined);
    setSubpage(next);
    setQuery("");
    setActiveIndex(0);
  };

  const copyAbsoluteUrl = (path: string) => () => {
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    void copy(`${base}${path}`);
    onClose();
  };

  const pins = pinsQuery.data?.pins ?? [];
  const isCurrentIssuePinned = Boolean(currentIssue && pins.some(pin => pin.itemType === "issue" && pin.itemId === currentIssue.id));
  const isCurrentProjectPinned = Boolean(currentProject && pins.some(pin => pin.itemType === "project" && pin.itemId === currentProject.id));

  async function runWithError(work: () => Promise<unknown>) {
    setActionError(undefined);
    try {
      await work();
      onClose();
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  const contextLabel = currentIssue ? currentIssue.identifier : currentProject ? currentProject.name : "";
  const groupLabels: Record<GroupKey, string> = {
    context: contextLabel,
    recent: t("commandGroupRecent"),
    actions: t("commandGroupActions"),
    pages: t("commandGroupPages"),
    issues: t("commandGroupIssues"),
    comments: t("commandGroupComments"),
    docs: t("commandGroupDocs"),
    chats: t("commandGroupChats"),
    projects: t("commandGroupProjects"),
    views: t("commandGroupViews"),
    members: t("commandGroupMembers"),
    agents: t("commandGroupAgents"),
    squads: t("commandGroupSquads"),
    autopilots: t("commandGroupAutopilots"),
    skills: t("commandGroupSkills"),
    workspaces: t("commandGroupWorkspaces"),
  };

  const commands: Command[] = [];
  const commandsAllowed = !subpage && (scope === "all" || scope === "commands") && effectiveCategory === "all";

  if (commandsAllowed) {
    // 1. Contextual commands for the currently open issue or project.
    const rawContextCommands: Array<Command & { keywords: string }> = [];
    if (currentIssue) {
      rawContextCommands.push(
        {
          id: "ctx-issue-status", group: "context", label: t("commandIssueChangeStatus"),
          keywords: "status state move", hasSubpage: true, run: enterSubpage("issue-status"),
        },
        {
          id: "ctx-issue-assignee", group: "context", label: t("commandIssueAssign"),
          keywords: "assign assignee owner", hasSubpage: true, run: enterSubpage("issue-assignee"),
        },
        {
          id: "ctx-issue-priority", group: "context", label: t("commandIssueSetPriority"),
          keywords: "priority urgent high low", hasSubpage: true, run: enterSubpage("issue-priority"),
        },
        {
          id: "ctx-issue-labels", group: "context", label: t("commandIssueEditLabels"),
          keywords: "label labels tag", hasSubpage: true, run: enterSubpage("issue-labels"),
        },
        {
          id: "ctx-issue-project", group: "context", label: t("commandIssueMoveProject"),
          keywords: "project move", hasSubpage: true, run: enterSubpage("issue-project"),
        },
        ...(guest ? [] : [{
          id: "ctx-issue-quick-action", group: "context" as const, label: t("commandIssueRunQuickAction"),
          keywords: "quick action prompt run", icon: BoltIcon, hasSubpage: true, run: enterSubpage("issue-quick-action"),
        }]),
        {
          id: "ctx-issue-subscribe", group: "context",
          label: t(currentIssue.subscribed ? "commandIssueUnsubscribe" : "commandIssueSubscribe"),
          keywords: "subscribe unsubscribe watch",
          run: () => { void runWithError(() => setSubscribed.mutateAsync({ id: currentIssue.id, subscribed: !currentIssue.subscribed })); },
        },
        {
          id: "ctx-issue-pin", group: "context",
          label: t(isCurrentIssuePinned ? "commandIssueUnpin" : "commandIssuePin"),
          keywords: "pin unpin sidebar",
          run: () => {
            void runWithError(() => isCurrentIssuePinned
              ? deletePin.mutateAsync({ itemType: "issue", itemId: currentIssue.id })
              : createPin.mutateAsync({ itemType: "issue", itemId: currentIssue.id }));
          },
        },
        {
          id: "ctx-issue-copy-link", group: "context", label: t("commandIssueCopyLink"),
          keywords: "copy url link",
          run: copyAbsoluteUrl(paths.issue(workspace.slug, currentIssue.identifier)),
        },
        {
          id: "ctx-issue-copy-id", group: "context", label: t("commandIssueCopyId"),
          keywords: "copy id identifier",
          run: () => { void copy(currentIssue.identifier); onClose(); },
        },
      );
    } else if (currentProject) {
      rawContextCommands.push(
        {
          id: "ctx-project-status", group: "context", label: t("commandProjectChangeStatus"),
          keywords: "status state project", hasSubpage: true, run: enterSubpage("project-status"),
        },
        {
          id: "ctx-project-new-issue", group: "context", label: t("commandProjectNewIssue"),
          keywords: `new create issue task ${t("commandKeywordsCreate")}`, icon: PlusIcon, run: onCreateIssue,
        },
        {
          id: "ctx-project-pin", group: "context",
          label: t(isCurrentProjectPinned ? "commandProjectUnpin" : "commandProjectPin"),
          keywords: "pin unpin sidebar",
          run: () => {
            void runWithError(() => isCurrentProjectPinned
              ? deletePin.mutateAsync({ itemType: "project", itemId: currentProject.id })
              : createPin.mutateAsync({ itemType: "project", itemId: currentProject.id }));
          },
        },
        {
          id: "ctx-project-copy-link", group: "context", label: t("commandProjectCopyLink"),
          keywords: "copy url link",
          run: copyAbsoluteUrl(paths.project(workspace.slug, currentProject.id)),
        },
      );
    }

    for (const cmd of rawContextCommands) {
      if (!searchText || scoreRow(cmd.label, [cmd.keywords], searchText) > 0) {
        commands.push(cmd);
      }
    }

    // 2. Recent visited issues/projects in blank root state.
    if (!trimmed && scope === "all") {
      for (const recent of recentPages.slice(0, 6)) {
        const href = recent.type === "issue"
          ? paths.issue(workspace.slug, recent.identifier ?? recent.id)
          : paths.project(workspace.slug, recent.id);
        commands.push({
          id: `recent-${recent.type}-${recent.id}`,
          group: "recent",
          label: recent.name,
          code: recent.identifier,
          icon: recent.type === "issue" ? ChecklistIcon : ProjectBoardIcon,
          href,
          run: go(href),
        });
      }
    }

    // 3. Global actions.
    const createKeywords = `new create issue task ${t("commandKeywordsCreate")}`;
    const createProjectKeywords = `new create project ${t("projects")}`;
    const quickChatKeywords = `chat quick chat ${t("commandKeywordsQuickChat")}`;
    const markInboxKeywords = `inbox read clear mark all ${t("commandKeywordsInbox")}`;
    const guideKeywords = `onboarding guide setup start ${t("commandKeywordsGuide")}`;
    const workspaceKeywords = `workspace create add ${t("commandKeywordsWorkspace")}`;

    const pushActionIfMatched = (cmd: Command, keywords: string) => {
      if (!searchText) {
        commands.push(cmd);
        return;
      }
      const score = scoreRow(cmd.label, [keywords], searchText);
      if (score > 0) commands.push({ ...cmd, score });
    };

    pushActionIfMatched(
      { id: "create-issue", group: "actions", label: t("issueNew"), icon: PlusIcon, run: onCreateIssue },
      createKeywords,
    );
    const newProjectHref = `${paths.projects(workspace.slug)}?new=1`;
    if (!guest) {
      pushActionIfMatched(
        {
          id: "create-project", group: "actions", label: t("projectCreate"), icon: PlusIcon,
          href: newProjectHref, run: go(newProjectHref),
        },
        createProjectKeywords,
      );
    }
    if (onOpenQuickChat) {
      pushActionIfMatched(
        {
          id: "open-quick-chat", group: "actions", label: t("commandOpenQuickChat"), icon: SpeechIcon,
          run: () => {
            onClose();
            onOpenQuickChat();
          },
        },
        quickChatKeywords,
      );
    }
    if ((inboxQuery.data?.unreadCount ?? 0) > 0) {
      pushActionIfMatched(
        {
          id: "mark-all-inbox-read", group: "actions", label: t("commandMarkAllInboxRead"), icon: InboxIcon,
          run: () => { void runWithError(() => markAllInboxRead.mutateAsync()); },
        },
        markInboxKeywords,
      );
    }
    if (!guest) {
      pushActionIfMatched(
        {
          id: "open-guide", group: "actions", label: t("commandOpenGuide"), icon: ChecklistIcon,
          run: () => {
            reopen(workspace.id);
            push(paths.issues(workspace.slug));
            onClose();
          },
        },
        guideKeywords,
      );
    }
    pushActionIfMatched(
      {
        id: "create-workspace", group: "actions", label: t("commandCreateWorkspace"), icon: PlusIcon,
        href: paths.onboarding(),
        run: () => {
          push(paths.onboarding());
          onClose();
        },
      },
      workspaceKeywords,
    );

    for (const entry of themeEntries) {
      pushActionIfMatched(
        {
          id: `theme-${entry.value}`, group: "actions", label: entry.label, icon: entry.icon,
          current: theme === entry.value,
          run: () => {
            setTheme(entry.value);
            onClose();
          },
        },
        entry.keywords,
      );
    }

    // 4. Navigation pages (preserve declared order on equal scores).
    const matchedPages: Array<{ cmd: Command; score: number }> = [];
    for (const page of pageEntries) {
      const href = page.href(workspace.slug);
      const cmd: Command = {
        id: `page-${page.key}`, group: "pages", label: page.label, icon: page.icon, href, run: go(href),
      };
      if (!searchText) {
        matchedPages.push({ cmd, score: 0 });
      } else {
        const score = scoreRow(page.label, [page.keywords], searchText);
        if (score > 0) matchedPages.push({ cmd, score });
      }
    }
    if (searchText) {
      matchedPages.sort((a, b) => b.score - a.score);
    }
    for (const entry of matchedPages) commands.push(entry.cmd);
  }

  // 5. Server search results (issues, comments, docs, chats, projects).
  const querySettled = Boolean(serverQueryEnabled && debounced && debounced === searchText);
  const useFallbackSearch = workspaceSearch.isError;
  const searchingWorkspace = serverQueryEnabled && (
    debounced !== searchText
    || workspaceSearch.isFetching
    || (useFallbackSearch && issueSearch.isFetching)
  );

  const statusByKey = new Map(statuses.data?.statuses.map(status => [status.key, status]));
  if (querySettled && workspaceSearch.isSuccess) {
    const orderedResults = partitionCancelled(
      workspaceSearch.data.results,
      item => {
        const sub = (item.subtitle ?? "").toLocaleLowerCase();
        return sub.includes("cancelled") || sub.includes("canceled");
      },
      item => {
        const qLower = searchText.toLocaleLowerCase();
        return (item.issueIdentifier ?? "").toLocaleLowerCase() === qLower
          || (item.title ?? "").toLocaleLowerCase() === qLower;
      },
    );
    for (const item of orderedResults) {
      let localizedDetail = item.subtitle?.trim() || undefined;
      if (localizedDetail === "Document") localizedDetail = t("commandSearchCategoryDocs");
      else if (localizedDetail === "Chat") localizedDetail = t("commandSearchCategoryChats");
      else if (localizedDetail === "Project") localizedDetail = t("commandSearchCategoryProjects");
      else if (item.kind === "project") {
        const status = localizedDetail === "canceled" ? "cancelled" : localizedDetail;
        localizedDetail = PROJECT_STATUSES.find(entry => entry.value === status)?.label() ?? localizedDetail;
      }
      else if (item.kind === "issue" && localizedDetail?.includes(" · ")) {
        const [prefix, rawStatus] = localizedDetail.split(" · ");
        if (rawStatus) {
          const found = statusByKey.get(rawStatus);
          const statusText = found ? statusLabel(found) : statusKeyLabel(rawStatus);
          localizedDetail = prefix ? `${prefix} · ${statusText}` : statusText;
        }
      }
      const href = searchItemHref(workspace.slug, item, item.issueIdentifier === currentIssueIdentifier ? pathname + search : undefined);
      const label = item.title || item.issueIdentifier || item.id;
      commands.push({
        id: `search-${item.kind}-${item.id}`,
        group: searchItemGroup(item.kind),
        label,
        code: item.issueIdentifier || undefined,
        detail: localizedDetail,
        snippet: searchSnippet(item, label),
        matchRanges: item.matchRanges,
        icon: searchItemIcon(item.kind),
        href,
        run: go(href),
      });
    }
  } else if (querySettled && useFallbackSearch && (effectiveCategory === "all" || effectiveCategory === "issue")) {
    const orderedIssues = partitionCancelled(
      issueSearch.data?.issues ?? [],
      item => statusByKey.get(item.statusKey)?.category === "closed",
      item => item.identifier.toLocaleLowerCase() === searchText.toLocaleLowerCase(),
    );
    for (const issue of orderedIssues) {
      const status = statusByKey.get(issue.statusKey);
      const href = paths.issue(workspace.slug, issue.identifier);
      commands.push({
        id: `issue-${issue.id}`, group: "issues", label: issue.title, code: issue.identifier,
        detail: status ? statusLabel(status) : statusKeyLabel(issue.statusKey),
        icon: ChecklistIcon, href, run: go(href),
      });
    }
  }

  // 6. Client-side workspace entities; members, agents and squads open member pages a guest cannot use.
  if (!guest && !subpage && (scope === "people" || (scope === "all" && terms.length > 0 && effectiveCategory === "all"))) {
    const peopleQuery = searchText;
    const activeMembers = membersQuery.data?.members ?? [];
    const memberHits = activeMembers
      .map(member => {
        if (!peopleQuery) return { member, score: 10 };
        const nameScore = scoreText(member.name, peopleQuery);
        const emailScore = member.email.toLocaleLowerCase().includes(peopleQuery.toLocaleLowerCase()) ? 40 : 0;
        const kwScore = scoreRow(member.name, [member.role, "members", "people", "team", t("commandGroupMembers")], peopleQuery);
        return { member, score: Math.max(nameScore, emailScore, kwScore) };
      })
      .filter(entry => entry.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, ENTITY_LIMIT);

    for (const { member } of memberHits) {
      const href = paths.members(workspace.slug);
      commands.push({
        id: `members-${member.userId}`,
        group: "members",
        label: member.name,
        detail: member.email,
        icon: UserPersonIcon,
        href,
        run: go(href),
      });
    }

    const activeAgents = (agents.data?.agents ?? []).filter(agent => agent.archivedAt === null);
    const agentHits = activeAgents
      .map(agent => ({
        agent,
        score: !peopleQuery ? 10 : Math.max(scoreText(agent.name, peopleQuery), matchesAnyTerm(terms, agent.name, agent.description) ? 30 : 0),
      }))
      .filter(entry => entry.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, ENTITY_LIMIT);

    for (const { agent } of agentHits) {
      const href = paths.agent(workspace.slug, agent.id);
      commands.push({
        id: `agents-${agent.id}`, group: "agents", label: agent.name,
        detail: agent.description || undefined, icon: BotIcon, href, run: go(href),
      });
    }

    const activeSquads = (squads.data?.squads ?? []).filter(squad => squad.archivedAt === null);
    const squadHits = activeSquads
      .map(squad => ({
        squad,
        score: !peopleQuery ? 10 : Math.max(scoreText(squad.name, peopleQuery), matchesAnyTerm(terms, squad.name, squad.description) ? 30 : 0),
      }))
      .filter(entry => entry.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, ENTITY_LIMIT);

    for (const { squad } of squadHits) {
      const href = paths.squad(workspace.slug, squad.id);
      commands.push({
        id: `squads-${squad.id}`, group: "squads", label: squad.name,
        detail: squad.description || undefined, icon: TeamIcon, href, run: go(href),
      });
    }

    // Best-match quick action for top-matching agent in default scope.
    const topAgent = scope === "all" && agentHits[0] && agentHits[0].score >= 60 ? agentHits[0].agent : undefined;
    if (topAgent) {
      const chatHref = paths.chats(workspace.slug);
      commands.push({
        id: `best-chat-agent-${topAgent.id}`,
        group: "actions",
        label: t("commandChatWithAgent", { name: topAgent.name }),
        icon: SpeechIcon,
        href: chatHref,
        run: () => {
          onClose();
          if (onOpenQuickChat) onOpenQuickChat();
          else push(chatHref);
        },
      });
    }
  }

  if (!subpage && scope === "all" && terms.length > 0 && effectiveCategory === "all") {
    // Projects fallback (when /api/search failed or hasn't returned the project yet).
    if (!workspaceSearch.isSuccess) {
      const matchingProjects = partitionCancelled(
        (projects.data?.projects ?? []).filter(item => matchesAnyTerm(terms, item.name)),
        item => item.status === "cancelled",
        item => item.name.toLocaleLowerCase() === searchText.toLocaleLowerCase(),
      ).slice(0, ENTITY_LIMIT);
      for (const item of matchingProjects) {
        if (commands.some(existing => existing.group === "projects" && existing.id.endsWith(`-${item.id}`))) continue;
        const href = paths.project(workspace.slug, item.id);
        commands.push({
          id: `projects-${item.id}`, group: "projects", label: item.name,
          icon: ProjectBoardIcon, href, run: go(href),
        });
      }
    }

    // Built-in & saved views.
    const builtinViews: Array<{ id: string; label: string; keywords: string; href: string }> = [
      { id: "running", label: t("issuePresetRunning"), keywords: "running agent active", href: paths.issuesPreset(workspace.slug, "running") },
      { id: "subscribed", label: t("issuePresetSubscribed"), keywords: "subscribed watching following", href: paths.issuesPreset(workspace.slug, "subscribed") },
      { id: "unassigned_project", label: t("issuePresetUnassignedProject"), keywords: "no project unassigned", href: paths.issuesPreset(workspace.slug, "unassigned_project") },
    ];
    for (const view of builtinViews) {
      if (scoreRow(view.label, [view.keywords, "views", t("commandGroupViews")], searchText) > 0) {
        commands.push({
          id: `view-builtin-${view.id}`,
          group: "views",
          label: view.label,
          icon: LayersIcon,
          href: view.href,
          run: go(view.href),
        });
      }
    }
    for (const view of (viewsQuery.data?.views ?? []).filter(v => scoreRow(v.name, ["views", t("commandGroupViews")], searchText) > 0).slice(0, ENTITY_LIMIT)) {
      const href = view.projectId ? paths.project(workspace.slug, view.projectId) : paths.issues(workspace.slug);
      commands.push({
        id: `view-saved-${view.id}`,
        group: "views",
        label: view.name,
        icon: LayersIcon,
        href,
        run: () => {
          issueView?.applyView(view.projectId ?? undefined, {
            id: view.id,
            layout: view.layout,
            hiddenColumns: view.hiddenColumns,
            filters: view.filters,
            groupBy: view.groupBy,
            swimlaneBy: view.swimlaneBy,
            sortBy: view.sortBy,
            sortDir: view.sortDir,
            includeSubtasks: view.includeSubtasks,
            cardProperties: view.cardProperties,
          });
          onClose();
          push(href);
        },
      });
    }

    // Autopilots.
    for (const autopilot of (autopilotsQuery.data?.autopilots ?? [])
      .filter(item => matchesAnyTerm(terms, item.name, item.description ?? ""))
      .slice(0, ENTITY_LIMIT)) {
      const href = paths.settingsAutopilots(workspace.slug);
      commands.push({
        id: `autopilots-${autopilot.id}`,
        group: "autopilots",
        label: autopilot.name,
        detail: autopilot.description || undefined,
        icon: BoltIcon,
        href,
        run: go(href),
      });
    }

    // Skills.
    for (const item of (skills.data?.skills ?? []).filter(s => matchesAnyTerm(terms, s.name, s.description ?? "")).slice(0, ENTITY_LIMIT)) {
      const href = paths.skill(workspace.slug, item.id);
      commands.push({
        id: `skills-${item.id}`, group: "skills", label: item.name,
        detail: item.description || undefined, icon: BadgeRibbonIcon, href, run: go(href),
      });
    }

    // Other workspaces (switch workspace).
    const otherWorkspaces = me.workspaces
      .filter(ws => ws.id !== workspace.id)
      .map(ws => ({
        ws,
        score: Math.max(
          scoreRow(ws.name, ["switch", "workspace", t("commandKeywordsWorkspace")], searchText),
          ws.slug.toLocaleLowerCase().includes(searchText.toLocaleLowerCase()) ? 40 : 0,
        ),
      }))
      .filter(entry => entry.score > 0)
      .sort((a, b) => b.score - a.score);
    for (const { ws } of otherWorkspaces) {
      const href = paths.workspace(ws.slug);
      commands.push({
        id: `workspace-${ws.id}`,
        group: "workspaces",
        label: ws.name,
        detail: `/${ws.slug}`,
        href,
        run: go(href),
      });
    }
  } else if (!subpage && scope === "all" && terms.length > 0 && effectiveCategory === "project" && useFallbackSearch) {
    for (const item of (projects.data?.projects ?? []).filter(p => matchesAnyTerm(terms, p.name)).slice(0, ENTITY_LIMIT)) {
      const href = paths.project(workspace.slug, item.id);
      commands.push({
        id: `projects-${item.id}`, group: "projects", label: item.name,
        icon: ProjectBoardIcon, href, run: go(href),
      });
    }
  }

  const totalItems = subpage ? subpageState.options.length : commands.length;
  const active = totalItems === 0 ? -1 : Math.min(activeIndex, totalItems - 1);
  const optionId = (index: number) => `${listId}-option-${index}`;
  const activeId = active >= 0 ? optionId(active) : undefined;
  const activeCommand = !subpage && active >= 0 ? commands[active] : undefined;

  useEffect(() => {
    if (activeId) document.getElementById(activeId)?.scrollIntoView?.({ block: "nearest" });
  }, [activeId]);

  function popSubpage() {
    setActionError(undefined);
    if (initialPage && subpage === initialPage) {
      onClose();
      return;
    }
    setSubpage(null);
    setQuery("");
    setActiveIndex(0);
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;

    const isDown = event.key === "ArrowDown" || (event.ctrlKey && !event.metaKey && !event.altKey && event.key.toLowerCase() === "n");
    const isUp = event.key === "ArrowUp" || (event.ctrlKey && !event.metaKey && !event.altKey && event.key.toLowerCase() === "p");

    if (isDown || isUp) {
      event.preventDefault();
      if (totalItems === 0) return;
      const step = isDown ? 1 : -1;
      setActiveIndex((Math.max(active, 0) + step + totalItems) % totalItems);
    } else if (event.key === "Backspace" && subpage && query === "") {
      event.preventDefault();
      popSubpage();
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (active < 0) return;
      if (subpage) {
        void subpageState.options[active]?.run();
      } else {
        const chosen = commands[active];
        if (!chosen) return;
        if ((event.metaKey || event.ctrlKey) && chosen.href) {
          openHrefInNewTab(chosen.href);
          onClose();
        } else {
          chosen.run();
        }
      }
    } else if (event.key === "Escape") {
      event.preventDefault();
      if (subpage && !(initialPage && subpage === initialPage)) {
        popSubpage();
      } else {
        onClose();
      }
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

  const scopeBadge = !subpage ? scopeBadgeLabel(scope) : null;
  const showCategoryPills = !subpage && scope === "all" && trimmed.length > 0;

  return (
    <dialog {...modal} aria-label={t("commandPaletteLabel")}
      onClick={event => {
        if (event.target === event.currentTarget) onClose();
      }}
      className="mx-auto mt-[12vh] max-h-[min(36rem,78vh)] w-[calc(100%-2rem)] max-w-xl flex-col overflow-hidden rounded-panel border border-divider
        bg-surface p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex">
      {subpage && (
        <div className="flex shrink-0 items-center gap-2 border-b border-divider bg-surface-subtle/40 px-3.5 py-2 text-caption">
          <button
            type="button"
            onClick={popSubpage}
            className="cursor-pointer rounded-control px-1.5 py-0.5 text-muted transition-colors hover:bg-surface-subtle hover:text-ink"
          >
            ← {t("commandSubpageBack")}
          </button>
          {contextLabel && (
            <>
              <span className="text-muted/60">/</span>
              <span className="truncate font-mono text-muted">{contextLabel}</span>
            </>
          )}
          <span className="text-muted/60">/</span>
          <span className="truncate font-medium text-ink">{subpageTitle(subpage)}</span>
        </div>
      )}
      <div className="flex shrink-0 items-center gap-2.5 border-b border-divider px-3.5">
        <span className="text-muted"><SearchIcon /></span>
        {scopeBadge && (
          <Badge tone="info" className="shrink-0">{scopeBadge}</Badge>
        )}
        <input ref={inputRef} type="text" role="combobox" aria-autocomplete="list" aria-expanded="true"
          aria-controls={listId} aria-activedescendant={activeId} aria-label={t("quickSearch")}
          placeholder={subpage ? t("commandSubpagePlaceholder") : t("quickSearchPlaceholder")}
          autoFocus autoComplete="off" spellCheck={false}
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
      {actionError && (
        <div className="shrink-0 border-b border-divider px-3.5 py-2">
          <Callout tone="warning" role="alert">{actionError}</Callout>
        </div>
      )}
      {showCategoryPills && (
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
        {subpage ? (
          <>
            {subpageState.loading && subpageState.options.length === 0 ? (
              <p role="status" className="px-4 py-8 text-center text-caption text-muted">{t("loading")}</p>
            ) : subpageState.options.length === 0 ? (
              <p className="px-4 py-8 text-center text-caption text-muted">
                {subpageState.emptyMessage ?? t("commandEmpty")}
              </p>
            ) : (
              subpageState.options.map((option, index) => {
                const Glyph = option.icon;
                const selected = index === active;
                return (
                  <div
                    key={option.id}
                    id={optionId(index)}
                    role="option"
                    aria-selected={selected}
                    tabIndex={-1}
                    onMouseDown={event => event.preventDefault()}
                    onMouseMove={() => { if (index !== active) setActiveIndex(index); }}
                    onClick={() => { void option.run(); }}
                    className={`flex min-h-9 cursor-pointer items-center gap-2.5 rounded-control px-2.5 py-1.5 text-[13.5px] transition-colors ${
                      selected ? "bg-surface-subtle text-ink" : "text-ink/90"
                    }`}
                  >
                    {option.color && (
                      <span aria-hidden="true" className="size-2.5 shrink-0 rounded-full" style={{ backgroundColor: option.color }} />
                    )}
                    {Glyph && <span className={selected ? "text-ink" : "text-muted"}><Glyph /></span>}
                    <span className="min-w-0 flex-1 truncate">
                      <HighlightedText text={option.label} query={query} />
                    </span>
                    {option.warning && <Badge tone="warning">{option.warning}</Badge>}
                    {option.detail && (
                      <span className="max-w-[45%] shrink-0 truncate text-caption text-muted">{option.detail}</span>
                    )}
                    <SubpageCheckmark checked={option.checked} />
                  </div>
                );
              })
            )}
          </>
        ) : (
          <>
            {groups.map(({ group, items }) => {
              const headingId = `${listId}-${group}`;
              return (
                <div key={group} role="group" aria-labelledby={headingId} className="pb-1 not-first:pt-1">
                  <p id={headingId} className="px-2.5 pt-1.5 pb-1 text-dense font-medium tracking-wide text-muted uppercase">
                    {groupLabels[group]}
                  </p>
                  {items.map(({ command, index }) => (
                    <CommandRow
                      key={command.id}
                      id={optionId(index)}
                      command={command}
                      query={searchText}
                      selected={index === active}
                      onClose={onClose}
                      onHover={() => { if (index !== active) setActiveIndex(index); }}
                    />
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
          </>
        )}
      </div>
      <CommandPaletteFooter
        inSubpage={Boolean(subpage)}
        searching={searchingWorkspace}
        hasCommands={totalItems > 0}
        canOpenInNewTab={Boolean(activeCommand?.href)}
      />
    </dialog>
  );
}

function CommandRow({ id, command, query, selected, onClose, onHover }: {
  id: string;
  command: Command;
  query: string;
  selected: boolean;
  onClose: () => void;
  onHover: () => void;
}) {
  const { icon: Glyph, code, label, detail, snippet, matchRanges, current, hasSubpage, href, run } = command;

  function handleClick(event: MouseEvent<HTMLDivElement>) {
    if ((event.metaKey || event.ctrlKey) && href) {
      event.preventDefault();
      openHrefInNewTab(href);
      onClose();
      return;
    }
    run();
  }

  return (
    <div id={id} role="option" aria-selected={selected} tabIndex={-1}
      title={code ? `${t("commandOpenIssue")} ${code}` : undefined}
      // Keep focus in the search field so keyboard navigation continues after pointer use.
      onMouseDown={event => event.preventDefault()}
      onMouseMove={onHover}
      onClick={handleClick}
      className={`grid min-h-9 cursor-pointer gap-0.5 rounded-control px-2.5 py-1.5 text-[13.5px] transition-colors ${
        selected ? "bg-surface-subtle text-ink" : "text-ink/90"}`}>
      <div className="flex min-w-0 items-center gap-2.5">
        {Glyph && <span className={selected ? "text-ink" : "text-muted"}><Glyph /></span>}
        {code && (
          <span className="shrink-0 font-mono text-caption text-muted">
            <HighlightedText text={code} query={query} />
          </span>
        )}
        <span className="min-w-0 flex-1 truncate">
          <HighlightedText text={label} query={query} />
        </span>
        {detail && (
          <span className="max-w-[45%] shrink-0 truncate text-caption text-muted">
            <HighlightedText text={detail} query={query} />
          </span>
        )}
        {hasSubpage && (
          <span aria-hidden="true" className="shrink-0 text-caption text-muted">›</span>
        )}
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
