import {
  paths,
  type Agent,
  type Autopilot,
  type Issue,
  type IssueDetail,
  type Member,
  type Project,
  type ProjectListItem,
  type SavedIssueView,
  type SearchCategory,
  type SearchResultItem,
  type SkillSummary,
  type Squad,
  type Status,
  type ThemePreference,
  type Workspace,
} from "@baton/core";
import {
  BadgeRibbonIcon, BotIcon, ChecklistIcon, InboxIcon, PlusIcon, ProjectBoardIcon, SpeechIcon, TeamIcon,
} from "@baton/ui";
import type { ReactNode } from "react";
import { t } from "../i18n";
import type { WorkPage } from "../platform/current-work-page";
import type { useOptionalIssueView } from "../shared/issue-view-provider";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { partitionCancelled, scoreRow, scoreText, type SearchScope } from "./command-palette-matching";
import {
  BoltIcon, DocsBookIcon, LayersIcon, themeEntries, UserPersonIcon,
  type Command, type GroupKey, type PageEntry,
} from "./command-palette-render";
import { PROJECT_STATUSES, type CommandPaletteSubpage } from "./command-palette-subpages";

const ENTITY_LIMIT = 5;

/** Every whitespace-separated term must appear somewhere in the haystack. */
function matchesAnyTerm(terms: readonly string[], ...haystack: readonly string[]): boolean {
  if (!terms.length) return true;
  const text = haystack.join(" ").toLocaleLowerCase();
  return terms.every(term => text.includes(term));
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

export function scopeBadgeLabel(scope: SearchScope): string | null {
  switch (scope) {
    case "commands": return t("commandScopeCommands");
    case "issues": return t("commandScopeIssues");
    case "people": return t("commandScopePeople");
    default: return null;
  }
}

export function appendContextAndNavigationCommands(commands: Command[], input: {
  workspace: Workspace;
  guest: boolean;
  searchText: string;
  trimmed: string;
  scope: SearchScope;
  currentIssue?: IssueDetail;
  currentProject?: Project;
  isCurrentIssuePinned: boolean;
  isCurrentProjectPinned: boolean;
  recentPages: readonly WorkPage[];
  unreadInboxCount: number;
  theme: ThemePreference;
  pageEntries: readonly PageEntry[];
  onCreateIssue: () => void;
  onOpenQuickChat?: (options?: { agentId?: string; chief?: boolean }) => void;
  onClose: () => void;
  push: (href: string) => void;
  go: (href: string) => () => void;
  enterSubpage: (next: CommandPaletteSubpage) => () => void;
  copyAbsoluteUrl: (path: string) => () => void;
  copyText: (text: string) => Promise<boolean>;
  setTheme: (theme: ThemePreference) => void;
  reopenGuide: (workspaceId: string) => void;
  runWithError: (work: () => Promise<unknown>) => Promise<void>;
  toggleIssueSubscribed: (issue: IssueDetail) => Promise<unknown>;
  toggleIssuePin: (issue: IssueDetail) => Promise<unknown>;
  toggleProjectPin: (project: Project) => Promise<unknown>;
  markAllInboxRead: () => Promise<unknown>;
}) {
  const {
    workspace, guest, searchText, trimmed, scope, currentIssue, currentProject,
    isCurrentIssuePinned, isCurrentProjectPinned, recentPages, unreadInboxCount, theme,
    pageEntries, onCreateIssue, onOpenQuickChat, onClose, push, go, enterSubpage,
    copyAbsoluteUrl, copyText, setTheme, reopenGuide, runWithError,
    toggleIssueSubscribed, toggleIssuePin, toggleProjectPin, markAllInboxRead,
  } = input;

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
        run: () => { void runWithError(() => toggleIssueSubscribed(currentIssue)); },
      },
      {
        id: "ctx-issue-pin", group: "context",
        label: t(isCurrentIssuePinned ? "commandIssueUnpin" : "commandIssuePin"),
        keywords: "pin unpin sidebar",
        run: () => { void runWithError(() => toggleIssuePin(currentIssue)); },
      },
      {
        id: "ctx-issue-copy-link", group: "context", label: t("commandIssueCopyLink"),
        keywords: "copy url link",
        run: copyAbsoluteUrl(paths.issue(workspace.slug, currentIssue.identifier)),
      },
      {
        id: "ctx-issue-copy-id", group: "context", label: t("commandIssueCopyId"),
        keywords: "copy id identifier",
        run: () => { void copyText(currentIssue.identifier); onClose(); },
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
        run: () => { void runWithError(() => toggleProjectPin(currentProject)); },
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
  if (unreadInboxCount > 0) {
    pushActionIfMatched(
      {
        id: "mark-all-inbox-read", group: "actions", label: t("commandMarkAllInboxRead"), icon: InboxIcon,
        run: () => { void runWithError(markAllInboxRead); },
      },
      markInboxKeywords,
    );
  }
  if (!guest) {
    pushActionIfMatched(
      {
        id: "open-guide", group: "actions", label: t("commandOpenGuide"), icon: ChecklistIcon,
        run: () => {
          reopenGuide(workspace.id);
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

export function appendServerSearchCommands(commands: Command[], input: {
  slug: string;
  pathname: string;
  search: string;
  currentIssueIdentifier?: string;
  searchText: string;
  effectiveCategory: SearchCategory;
  querySettled: boolean;
  workspaceSearchResults?: readonly SearchResultItem[];
  useFallbackSearch: boolean;
  fallbackIssues?: readonly Issue[];
  statusByKey: ReadonlyMap<string, Status>;
  go: (href: string) => () => void;
}) {
  const {
    slug, pathname, search, currentIssueIdentifier, searchText, effectiveCategory,
    querySettled, workspaceSearchResults, useFallbackSearch, fallbackIssues, statusByKey, go,
  } = input;

  if (querySettled && workspaceSearchResults) {
    const orderedResults = partitionCancelled(
      workspaceSearchResults,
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
      } else if (item.kind === "issue" && localizedDetail?.includes(" · ")) {
        const [prefix, rawStatus] = localizedDetail.split(" · ");
        if (rawStatus) {
          const found = statusByKey.get(rawStatus);
          const statusText = found ? statusLabel(found) : statusKeyLabel(rawStatus);
          localizedDetail = prefix ? `${prefix} · ${statusText}` : statusText;
        }
      }
      const href = searchItemHref(slug, item, item.issueIdentifier === currentIssueIdentifier ? pathname + search : undefined);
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
      fallbackIssues ?? [],
      item => statusByKey.get(item.statusKey)?.category === "closed",
      item => item.identifier.toLocaleLowerCase() === searchText.toLocaleLowerCase(),
    );
    for (const issue of orderedIssues) {
      const status = statusByKey.get(issue.statusKey);
      const href = paths.issue(slug, issue.identifier);
      commands.push({
        id: `issue-${issue.id}`, group: "issues", label: issue.title, code: issue.identifier,
        detail: status ? statusLabel(status) : statusKeyLabel(issue.statusKey),
        icon: ChecklistIcon, href, run: go(href),
      });
    }
  }
}

export function appendWorkspaceEntityCommands(commands: Command[], input: {
  workspace: Workspace;
  allWorkspaces: readonly Workspace[];
  guest: boolean;
  scope: SearchScope;
  searchText: string;
  terms: readonly string[];
  effectiveCategory: SearchCategory;
  workspaceSearchSucceeded: boolean;
  useFallbackSearch: boolean;
  members: readonly Member[];
  agents: readonly Agent[];
  squads: readonly Squad[];
  projects: readonly ProjectListItem[];
  savedViews: readonly SavedIssueView[];
  autopilots: readonly Autopilot[];
  skills: readonly SkillSummary[];
  issueView: ReturnType<typeof useOptionalIssueView>;
  onOpenQuickChat?: (options?: { agentId?: string; chief?: boolean }) => void;
  onClose: () => void;
  push: (href: string) => void;
  go: (href: string) => () => void;
}) {
  const {
    workspace, allWorkspaces, guest, scope, searchText, terms, effectiveCategory,
    workspaceSearchSucceeded, useFallbackSearch, members, agents, squads, projects,
    savedViews, autopilots, skills, issueView, onOpenQuickChat, onClose, push, go,
  } = input;

  // Client-side workspace entities; members, agents and squads open member pages a guest cannot use.
  if (!guest && (scope === "people" || (scope === "all" && terms.length > 0 && effectiveCategory === "all"))) {
    const peopleQuery = searchText;
    const memberHits = members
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
      const href = paths.member(workspace.slug, member.userId);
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

    const activeAgents = agents.filter(agent => agent.archivedAt === null);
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

    const activeSquads = squads.filter(squad => squad.archivedAt === null);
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
          if (onOpenQuickChat) {
            onOpenQuickChat(topAgent.isChiefOfStaff ? { chief: true, agentId: topAgent.id } : { agentId: topAgent.id });
          } else {
            push(chatHref);
          }
        },
      });
    }
  }

  if (scope === "all" && terms.length > 0 && effectiveCategory === "all") {
    // Projects fallback (when /api/search failed or hasn't returned the project yet).
    if (!workspaceSearchSucceeded) {
      const matchingProjects = partitionCancelled(
        projects.filter(item => matchesAnyTerm(terms, item.name)),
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
    for (const view of savedViews.filter(v => scoreRow(v.name, ["views", t("commandGroupViews")], searchText) > 0).slice(0, ENTITY_LIMIT)) {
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
    for (const autopilot of autopilots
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
    for (const item of skills.filter(s => matchesAnyTerm(terms, s.name, s.description ?? "")).slice(0, ENTITY_LIMIT)) {
      const href = paths.skill(workspace.slug, item.id);
      commands.push({
        id: `skills-${item.id}`, group: "skills", label: item.name,
        detail: item.description || undefined, icon: BadgeRibbonIcon, href, run: go(href),
      });
    }

    // Other workspaces (switch workspace).
    const otherWorkspaces = allWorkspaces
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
  } else if (scope === "all" && terms.length > 0 && effectiveCategory === "project" && useFallbackSearch) {
    for (const item of projects.filter(p => matchesAnyTerm(terms, p.name)).slice(0, ENTITY_LIMIT)) {
      const href = paths.project(workspace.slug, item.id);
      commands.push({
        id: `projects-${item.id}`, group: "projects", label: item.name,
        icon: ProjectBoardIcon, href, run: go(href),
      });
    }
  }
}
