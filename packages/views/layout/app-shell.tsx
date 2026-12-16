"use client";

import {
  chatSummaryQueryOptions, inboxCountQueryOptions, matchesSection, myReviewsQuery, paths,
  pluginText, projectsQueryOptions, publishedPluginPagesQueryOptions, useCreateChat,
} from "@baton/core";
import {
  Avatar, Badge, BarChartIcon, Callout, ChecklistIcon, ChevronsUpDownIcon, CollapseSidebarIcon,
  CopyIcon, DisclosureChevron, Drawer, ExpandSidebarIcon, FlowchartIcon, Icon, IconButton, LockIcon, Menu, MenuIcon, PlusIcon,
  popoverEnterClassName, ProjectBoardIcon, SearchIcon, SettingsGearIcon, SpeechIcon, StatusDot, TeamIcon,
  topBannerEnterClassName, useCopy,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import {
  lazy, Suspense, useEffect, useId, useLayoutEffect, useRef, useState,
  type KeyboardEvent as ReactKeyboardEvent, type MouseEvent as ReactMouseEvent, type MouseEventHandler, type ReactNode, type Ref,
} from "react";
import { errorMessage } from "../shared/error-message";
import { personalInviteRole, usePersonalInvites } from "../shared/personal-invites";
import { purgeLive } from "../shared/live-tickets";
import { CreateIssueProvider, type InitialIssueDraft } from "../shared/create-issue-context";
import { MemberDepartureDialog } from "../shared/member-departure-dialog";
import { OverlayLoading } from "../shared/load-feedback";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useOnboardingGuide } from "../platform/onboarding-guide";
import { QuickChatProvider, useQuickChat, type QuickChatOpenOptions, type QuickChatValue } from "../platform/quick-chat";
import { useRecordWorkPageVisit } from "../platform/current-work-page";
import { useRealtimeDisconnected } from "../platform/realtime";
import { SettingsDialogProvider } from "../settings/settings-dialog";
import { useAuth } from "../platform/auth-context";
import { monogramOf } from "../shared/monogram";
import {
  GLOBAL_CHORD_TIMEOUT_MS, armGlobalChord, clearGlobalChord, isGlobalChordPending, isNewChatShortcut, shouldIgnorePageShortcut,
} from "../shared/shortcut-guard";
import { BottomBar } from "./bottom-bar";
import { Pins } from "./pins";
import { useInboxSnoozeWake } from "./use-inbox-snooze-wake";
import { useSidebar } from "./sidebar-provider";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useInterfaceLanguage } from "../shared/use-interface-language";
import { formatModShortcut, useIsApplePlatform } from "../shared/platform-shortcut";

const QuickChatDrawer = lazy(() =>
  import("../chats/quick-chat-drawer").then(({ QuickChatDrawer }) => ({ default: QuickChatDrawer })),
);
const CommandPalette = lazy(() =>
  import("./command-palette").then(({ CommandPalette }) => ({ default: CommandPalette })),
);
const GlobalCreateIssue = lazy(() =>
  import("../issues/global-create-issue").then(({ GlobalCreateIssue }) => ({ default: GlobalCreateIssue })),
);
const AccountMenu = lazy(() => import("./account-menu"));
const KeyboardShortcutsDialog = lazy(() =>
  import("./keyboard-shortcuts-dialog").then(({ KeyboardShortcutsDialog }) => ({ default: KeyboardShortcutsDialog })),
);

type NavItem = {
  key: string;
  href: (slug: string) => string;
  matchPaths?: readonly ((slug: string) => string)[];
  label: string;
  icon: () => ReactNode;
};

function DocsBookIcon() {
  return (
    <Icon>
      <path d="M5.5 4.5A2 2 0 0 1 7.5 2.5h11v17h-11a2 2 0 0 0-2 2v-17Z" />
      <path d="M5.5 19.5h13v2h-11a2 2 0 0 1-2-2Z" />
      <path d="M9 7.5h6M9 11h6" />
    </Icon>
  );
}

const workNavItems: readonly NavItem[] = [
  {
    key: "issues",
    href: paths.issues,
    matchPaths: [paths.issues, paths.myIssues, paths.inbox, paths.myReviews, paths.views],
    get label() { return t("issues"); },
    icon: ChecklistIcon,
  },
];

const projectsNavItem: NavItem = {
  key: "projects", href: paths.projects, get label() { return t("projects"); }, icon: ProjectBoardIcon,
};

/** Chats and the workforce are members' tools; a guest keeps docs from this group. */
const guestWorkspaceNavKeys: ReadonlySet<string> = new Set(["docs"]);

const workspaceNavItems: readonly NavItem[] = [
  { key: "docs", href: paths.docs, get label() { return t("navDocs"); }, icon: DocsBookIcon },
  { key: "chats", href: paths.chats, get label() { return t("navChats"); }, icon: SpeechIcon },
  {
    key: "workforce",
    href: paths.agents,
    matchPaths: [paths.agents, paths.squads, paths.members, paths.skills, paths.apps, paths.runtimes, paths.usage],
    get label() { return t("navWorkforce"); },
    icon: TeamIcon,
  },
];

const dashboardNavItem: NavItem = {
  key: "dashboard", href: paths.dashboard, get label() { return t("navDashboard"); }, icon: BarChartIcon,
};

const settingsNavItem: NavItem = {
  key: "settings",
  href: paths.settings,
  get label() { return t("settings"); },
  icon: SettingsGearIcon,
};


function QuickActions({ collapsed, onOpenSearch, onOpenCreate }: {
  collapsed: boolean;
  onOpenSearch: () => void;
  onOpenCreate: () => void;
}) {
  const apple = useIsApplePlatform();
  if (collapsed) {
    return (
      <div className="mb-3 grid gap-1">
        <IconButton className="w-full!" aria-label={t("quickSearch")} title={t("quickSearch")}
          aria-haspopup="dialog" onClick={onOpenSearch}>
          <SearchIcon />
        </IconButton>
        <IconButton className="w-full!" aria-label={t("quickNewIssue")} title={t("quickNewIssue")}
          aria-haspopup="dialog" onClick={onOpenCreate}>
          <PlusIcon />
        </IconButton>
      </div>
    );
  }
  return (
    <div className="mb-3 flex items-center gap-1.5">
      <button type="button" aria-haspopup="dialog" aria-keyshortcuts="Meta+K Control+K" onClick={onOpenSearch}
        className="flex h-8 min-w-0 flex-1 cursor-pointer items-center justify-between gap-2 rounded-control border border-divider bg-surface px-2.5
          text-control text-muted shadow-[0_1px_1px_rgb(24_24_27/0.02)] transition-colors hover:border-border-strong hover:text-ink
          focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action">
        <SearchIcon />
        <span className="truncate">{t("quickSearch")}</span>
        <kbd aria-hidden="true" className="ml-auto rounded border border-divider bg-surface-subtle px-1 py-0.5 font-mono text-[10px] leading-none text-muted">
          {formatModShortcut("K", apple)}
        </kbd>
      </button>
      <IconButton variant="secondary" aria-label={t("quickNewIssue")} title={t("quickNewIssue")}
        aria-haspopup="dialog" onClick={onOpenCreate}>
        <PlusIcon />
      </IconButton>
    </div>
  );
}

function ShellNav({ id, collapsed, unreadChatCount, onClick, onCloseDrawer, onOpenSearch, onOpenCreate, onOpenShortcuts }: {
  id: string;
  collapsed: boolean;
  unreadChatCount: number;
  onClick?: MouseEventHandler<HTMLElement>;
  onCloseDrawer?: () => void;
  onOpenSearch: () => void;
  onOpenCreate: () => void;
  onOpenShortcuts: () => void;
}) {
  const { me, logout } = useAuth();
  const api = useApi();
  const workspace = useWorkspace();
  const guest = useIsGuest();
  const { push } = useNavigation();
  const { dismissed, reopen } = useOnboardingGuide();
  const [projectsExpanded, setProjectsExpanded] = useState(false);
  const settingsLink = useRef<HTMLAnchorElement>(null);
  const accountMenuId = useId();
  const [accountTrigger, setAccountTrigger] = useState<HTMLButtonElement | null>(null);
  const language = useInterfaceLanguage();
  const reviews = useQuery({ ...myReviewsQuery(api, workspace.id, me.user.id), enabled: !guest });
  const uiLanguage = useLanguage();
  const published = useQuery({ ...publishedPluginPagesQueryOptions(api, workspace.id), enabled: !guest });
  const extensions = published.data?.plugins.flatMap(plugin => plugin.ui.pages
    .filter(page => page.mount === "workspace").map(page => ({ pluginId: plugin.id, page, title: pluginText(page.title, uiLanguage) }))) ?? [];
  const inbox = useQuery(inboxCountQueryOptions(api, workspace.id));
  useInboxSnoozeWake(workspace.id, inbox.data?.nextSnoozeWakeAt);
  const projectsQuery = useQuery({ ...projectsQueryOptions(api, workspace.id), enabled: !collapsed && projectsExpanded });
  const inboxUnreadCount = inbox.data?.unreadCount ?? 0;
  const reviewsPendingCount = reviews.data?.reviews.length ?? 0;
  const activeSidebarProjects = (projectsQuery.data?.projects ?? []).filter(p => !p.archivedAt && p.status !== "cancelled");
  const sidebarProjects = activeSidebarProjects.slice(0, 8);
  const hiddenProjectsCount = Math.max(0, activeSidebarProjects.length - sidebarProjects.length);

  function renderLink({ key, href, matchPaths, label, icon: Glyph }: NavItem, isSettings = false) {
    const badgeCount = key === "issues" ? inboxUnreadCount + reviewsPendingCount : key === "chats" ? unreadChatCount : 0;
    const hasPendingReviews = key === "issues" && reviewsPendingCount > 0;
    const badgeDescription = hasPendingReviews
      ? t("inboxUnreadAndReviews", { unread: inboxUnreadCount, reviews: reviewsPendingCount })
      : key === "issues" ? t("inboxUnreadBadge", { count: inboxUnreadCount }) : `${badgeCount} ${t("chatUnreadCountUnit")}`;
    const title = badgeCount > 0 && key === "issues" ? `${label} · ${badgeDescription}` : collapsed ? label : undefined;
    return (
      <NavigationLink key={key} ref={isSettings ? settingsLink : undefined} href={href(workspace.slug)}
        matchPaths={matchPaths?.map(fn => fn(workspace.slug))}
        variant="nav" match="section" title={title}>
        <span className={`flex items-center gap-2.5 ${collapsed ? "justify-center" : ""}`}>
          <span className="relative inline-flex shrink-0">
            <Glyph />
            {collapsed && badgeCount > 0 && (
              <span
                data-collapsed-indicator={key}
                aria-hidden="true"
                className={`absolute -top-0.5 -right-0.5 size-2 rounded-full ring-2 ring-chrome ${
                  hasPendingReviews ? "bg-warning-ink" : "bg-action"
                }`}
              />
            )}
          </span>
          <span className={collapsed ? "sr-only" : undefined}>{label}</span>
          {badgeCount > 0 && (
            <>
              <span className="sr-only">{badgeDescription}</span>
              {!collapsed && <span aria-hidden="true"
                className={`ml-auto rounded-full px-1.5 py-0.5 text-dense leading-none font-medium tabular-nums ${
                  hasPendingReviews ? "bg-warning-surface text-warning-ink" : "bg-info-surface text-info-ink"
                }`}
              >{badgeCount}</span>}
            </>
          )}
        </span>
      </NavigationLink>
    );
  }

  return (
    <>
      <nav id={id} className="flex min-w-0 flex-1 flex-col overflow-y-auto" aria-label={t("workspaceNav")} onClick={onClick}>
        <QuickActions collapsed={collapsed} onOpenSearch={onOpenSearch} onOpenCreate={onOpenCreate} />
        <div className="mb-3 grid gap-0.5">
          {!collapsed && (
            <span className="px-2.5 pb-0.5 text-dense font-semibold tracking-wide text-muted">
              {t("navWorkSection")}
            </span>
          )}
          {workNavItems.map(item => renderLink(item))}
          {collapsed ? (
            renderLink(projectsNavItem)
          ) : (
            <>
              <div className="flex items-center gap-0.5">
                <div className="min-w-0 flex-1">{renderLink(projectsNavItem)}</div>
                <button
                  type="button"
                  aria-expanded={projectsExpanded}
                  aria-label={t("navToggleProjects")}
                  onClick={() => setProjectsExpanded(v => !v)}
                  className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted hover:bg-surface-subtle hover:text-ink"
                >
                  <DisclosureChevron expanded={projectsExpanded} className="size-3" />
                </button>
                {!guest && <button
                  type="button"
                  aria-label={t("navNewProject")}
                  title={t("navNewProject")}
                  onClick={() => {
                    push(`${paths.projects(workspace.slug)}?new=1`);
                    onCloseDrawer?.();
                  }}
                  className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted hover:bg-surface-subtle hover:text-ink"
                >
                  <PlusIcon />
                </button>}
              </div>
              {projectsExpanded && <div className="grid gap-0.5 pl-2 transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">
                {!guest && <NavigationLink href={paths.issuesPreset(workspace.slug, "unassigned_project")} variant="nav" match="exact">
                  <span className="truncate text-caption text-muted">{t("navNoProjectIssues")}</span>
                </NavigationLink>}
                {sidebarProjects.map(proj => (
                  <NavigationLink key={proj.id} href={paths.project(workspace.slug, proj.id)} variant="nav" match="exact">
                    <span className="flex min-w-0 items-center gap-1.5 text-caption">
                      {proj.icon && <span aria-hidden="true" className="shrink-0">{proj.icon}</span>}
                      <span className="truncate">{proj.name}</span>
                      {proj.visibility === "private" && <span role="img" aria-label={t("projectVisibilityPrivateBadge")}
                        title={t("projectVisibilityPrivateBadge")} className="inline-flex shrink-0 text-muted"><LockIcon /></span>}
                    </span>
                  </NavigationLink>
                ))}
                {hiddenProjectsCount > 0 && (
                  <NavigationLink href={paths.projects(workspace.slug)} variant="nav" match="exact">
                    <span className="truncate text-caption tabular-nums text-muted">
                      {t("workflowProjectsOverflow", { count: hiddenProjectsCount })}
                    </span>
                  </NavigationLink>
                )}
              </div>}
            </>
          )}
          {workspaceNavItems.filter(item => !guest || guestWorkspaceNavKeys.has(item.key)).map(item => renderLink(item))}
        </div>

        {!guest && extensions.length > 0 && <div role="group" aria-label={t("pluginExtensions")} className="mb-3 grid gap-0.5">
          {!collapsed && <span className="px-2.5 pb-0.5 text-dense font-semibold tracking-wide text-muted">{t("pluginExtensions")}</span>}
          {extensions.map(({ pluginId, page, title }) => <NavigationLink key={`${pluginId}/${page.id}`}
            href={paths.pluginPage(workspace.slug, pluginId, page.id)} variant="nav" title={collapsed ? title : undefined}>
            <span className={`flex min-w-0 items-center gap-2.5 ${collapsed ? "justify-center" : ""}`}>
              <span className="inline-flex shrink-0">
                {page.icon === "chart" ? <BarChartIcon /> : page.icon === "table" ? <ProjectBoardIcon /> : <DocsBookIcon />}
              </span>
              <span className={collapsed ? "sr-only" : "truncate"}>{title}</span>
            </span>
          </NavigationLink>)}
        </div>}

        {!collapsed && <Pins key={workspace.id} followingLink={settingsLink} />}
        <div className="mt-auto grid gap-0.5 border-t border-divider pt-2">
          {!guest && Boolean(dismissed[workspace.id]) && (
            <button
              type="button"
              title={collapsed ? t("guideReopen") : undefined}
              onClick={() => {
                reopen(workspace.id);
                push(paths.issues(workspace.slug));
                onCloseDrawer?.();
              }}
              className={`flex min-h-8 w-full cursor-pointer items-center gap-2.5 rounded-control px-2.5 py-1.5 text-left text-control text-muted transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${collapsed ? "justify-center px-0" : ""}`}
            >
              <ChecklistIcon />
              <span className={collapsed ? "sr-only" : "truncate"}>{t("guideReopen")}</span>
            </button>
          )}
          {!guest && renderLink(dashboardNavItem)}
          {renderLink(settingsNavItem, true)}
        </div>
      </nav>
      <div className="grid min-w-0 gap-2 border-t border-divider pt-2.5">
        {logout.isError && <Callout tone="warning" role="alert">{errorMessage(logout.error)}</Callout>}
        {language.error !== undefined && <Callout tone="warning" role="alert">{errorMessage(language.error)}</Callout>}
        <button type="button" aria-label={t("accountMenu", { name: me.user.name })}
          title={collapsed ? me.user.name : undefined} aria-haspopup="menu" aria-expanded={accountTrigger !== null}
          aria-controls={accountTrigger ? accountMenuId : undefined}
          onClick={event => {
            const button = event.currentTarget;
            setAccountTrigger(current => (current ? null : button));
          }}
          className={`flex min-h-9 w-full min-w-0 cursor-pointer items-center gap-2 rounded-control text-left transition-colors hover:bg-surface-subtle
            focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action aria-expanded:bg-surface-subtle
            ${collapsed ? "justify-center px-0" : "px-1.5"}`}>
          <Avatar kind="member" size="xs" name={me.user.name} avatar={me.user.avatar} seed={me.user.id} />
          {!collapsed && <>
            <span className="min-w-0 flex-1 truncate text-control font-medium text-ink">{me.user.name}</span>
            <span aria-hidden="true" className="shrink-0 text-muted"><ChevronsUpDownIcon /></span>
          </>}
        </button>
        {accountTrigger && (
          <Suspense fallback={null}>
            <AccountMenu id={accountMenuId} user={me.user} trigger={accountTrigger}
              onDismiss={() => setAccountTrigger(null)}
              onOpenProfile={() => {
                push(paths.settingsProfile(workspace.slug));
                onCloseDrawer?.();
              }}
              onChangeLanguage={next => void language.change(next)}
              onOpenShortcuts={onOpenShortcuts}
              onSignOut={() => logout.mutate()} />
          </Suspense>
        )}
      </div>
    </>
  );
}

/** Narrow windows only; wide windows reach the drawer from the bottom bar. */
function QuickChatLauncher({ quickChat, runningCount, ref, onTrigger }: {
  quickChat: QuickChatValue;
  runningCount: number;
  ref: Ref<HTMLButtonElement>;
  onTrigger: (element: HTMLElement) => void;
}) {
  return (
    <button ref={ref} type="button" aria-haspopup="dialog" aria-keyshortcuts="Meta+J Control+J"
      aria-label={runningCount > 0 ? t("quickChatLauncherRunning", { count: runningCount }) : undefined}
      onClick={event => {
        onTrigger(event.currentTarget);
        quickChat.openDrawer();
      }}
      className="fixed right-5 bottom-5 z-40 inline-flex h-10 cursor-pointer items-center gap-2 rounded-full border border-divider bg-surface px-3.5
        text-control font-medium text-ink shadow-(--shadow-popover) transition-colors hover:border-border-strong hover:bg-surface-subtle
        focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action max-sm:right-4 max-sm:bottom-4 md:hidden">
      <span className="text-info-ink"><SpeechIcon /></span>
      <span>{t("quickChatLauncher")}</span>
      {runningCount > 0 && <span aria-hidden="true" className="inline-flex items-center gap-1 rounded-full bg-info-surface px-1.5 py-0.5 text-dense text-info-ink tabular-nums">
        <StatusDot tone="busy" className="motion-safe:animate-pulse" />{runningCount}
      </span>}
      <kbd aria-hidden="true" className="rounded border border-divider bg-surface-subtle px-1 py-0.5 font-mono text-[10px] leading-none text-muted max-sm:hidden">{formatModShortcut("J")}</kbd>
    </button>
  );
}

type WorkspaceContextMenuState = {
  x: number;
  y: number;
  workspace: { name: string; slug: string };
};

function WorkspaceContextMenu({ state, guest, onClose, onNavigate, onCopyLink }: {
  state: WorkspaceContextMenuState;
  guest: boolean;
  onClose: () => void;
  onNavigate: (href: string) => void;
  onCopyLink?: (slug: string) => void;
}) {
  const panelRef = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState({ x: state.x, y: state.y });

  useLayoutEffect(() => {
    const panel = panelRef.current;
    if (!panel) return;
    const margin = 8;
    const rect = panel.getBoundingClientRect();
    if (rect.width > 0 && rect.height > 0) {
      const maxX = Math.max(margin, window.innerWidth - rect.width - margin);
      const maxY = Math.max(margin, window.innerHeight - rect.height - margin);
      const clampedX = Math.min(Math.max(margin, state.x), maxX);
      const clampedY = Math.min(Math.max(margin, state.y), maxY);
      setPosition(current => (current.x === clampedX && current.y === clampedY ? current : { x: clampedX, y: clampedY }));
    }
    panel.querySelector<HTMLButtonElement>('[role="menuitem"]')?.focus();
  }, [state.x, state.y]);

  useEffect(() => {
    function onPointerDown(event: Event) {
      if (event.target instanceof Node && !panelRef.current?.contains(event.target)) onClose();
    }
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    }
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("mousedown", onPointerDown, true);
    window.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("resize", onClose);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown, true);
      window.removeEventListener("mousedown", onPointerDown, true);
      window.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("resize", onClose);
    };
  }, [onClose]);

  function onMenuKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      onClose();
      return;
    }
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    const buttons = Array.from(panelRef.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]') ?? []);
    if (!buttons.length) return;
    event.preventDefault();
    const index = buttons.indexOf(event.target as HTMLButtonElement);
    const next = event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1 :
      index < 0 ? (event.key === "ArrowDown" ? 0 : buttons.length - 1) :
      (index + (event.key === "ArrowDown" ? 1 : -1) + buttons.length) % buttons.length;
    buttons[next]?.focus();
  }

  const slug = state.workspace.slug;
  const actionItems = [
    ...(guest ? [] : [
      { id: "general", label: t("workspaceActionGeneral"), icon: <SettingsGearIcon />, run: () => onNavigate(paths.settingsGeneral(slug)) },
      { id: "members", label: t("workspaceActionMembers"), icon: <TeamIcon />, run: () => onNavigate(paths.members(slug)) },
      { id: "workflows", label: t("workspaceActionWorkflows"), icon: <FlowchartIcon />, run: () => onNavigate(paths.settingsWorkflows(slug)) },
    ]),
    ...(onCopyLink ? [{ id: "copy-link", label: t("workspaceActionCopyLink"), icon: <CopyIcon />, run: () => onCopyLink(slug) }] : []),
  ];

  const itemClass = "flex w-full cursor-pointer items-center gap-2 rounded-control px-2.5 py-1.5 text-left text-control leading-5 text-ink transition-colors hover:bg-surface-subtle focus-visible:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action";

  return (
    <div
      ref={panelRef}
      role="menu"
      aria-label={t("workspaceManageMenu")}
      onKeyDown={onMenuKeyDown}
      style={{ left: `${position.x}px`, top: `${position.y}px` }}
      className={`fixed z-50 grid w-56 gap-px rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-left" })}`}
    >
      <div role="presentation" className="truncate px-2.5 pt-1.5 pb-1 text-caption font-medium text-muted">
        {state.workspace.name}
      </div>
      {actionItems.map(item => (
        <button
          key={item.id}
          type="button"
          role="menuitem"
          tabIndex={-1}
          className={itemClass}
          onClick={() => {
            onClose();
            item.run();
          }}
        >
          <span className="text-muted">{item.icon}</span>
          <span className="truncate">{item.label}</span>
        </button>
      ))}
      <div role="separator" className="my-1 border-t border-divider" />
      <button
        type="button"
        role="menuitem"
        tabIndex={-1}
        className={itemClass}
        onClick={() => {
          onClose();
          onNavigate(paths.onboarding());
        }}
      >
        <span className="text-muted"><PlusIcon /></span>
        <span className="truncate">{t("workspaceActionCreateNew")}</span>
      </button>
    </div>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  return (
    <QuickChatProvider>
      <SettingsDialogProvider>
        <AppShellFrame>{children}</AppShellFrame>
      </SettingsDialogProvider>
    </QuickChatProvider>
  );
}

function AppShellFrame({ children }: { children: ReactNode }) {
  useLanguage();
  const { me } = useAuth();
  const invitations = usePersonalInvites(me.user.id);
  const inviteCount = invitations.invites.length;
  useRecordWorkPageVisit(me.user.id);
  const workspace = useWorkspace();
  const guest = useIsGuest();
  // Leaving a workspace ends its connected live sessions.
  useEffect(() => () => purgeLive(scope => scope.workspaceId === workspace.id), [workspace.id]);
  const api = useApi();
  const createChatFromShell = useCreateChat(api, workspace.id);
  const chatSummaryOptions = chatSummaryQueryOptions(api, workspace.id);
  const { data: chatSummary } = useQuery({ ...chatSummaryOptions, enabled: !guest && chatSummaryOptions.enabled !== false });
  const { pathname, push } = useNavigation();
  const quickChat = useQuickChat();
  const quickChatOpen = quickChat?.open ?? false;
  const [lastQuickChatOpen, setLastQuickChatOpen] = useState(quickChatOpen);
  const [restoreQuickChatFocus, setRestoreQuickChatFocus] = useState(false);
  if (quickChatOpen !== lastQuickChatOpen) {
    setLastQuickChatOpen(quickChatOpen);
    setRestoreQuickChatFocus(!quickChatOpen);
  }
  const quickChatTrigger = useRef<HTMLElement | null>(null);
  const launcherRef = useRef<HTMLButtonElement>(null);
  const barNewChatRef = useRef<HTMLButtonElement>(null);
  const rememberQuickChatTrigger = (element: HTMLElement | null) => { quickChatTrigger.current = element; };
  // Closing the drawer removes whatever was focused inside it; hand focus back unless it already moved on.
  useLayoutEffect(() => {
    if (!restoreQuickChatFocus || (document.activeElement && document.activeElement !== document.body)) return;
    const shown = (element: HTMLElement | null | undefined): element is HTMLElement => Boolean(element?.isConnected)
      && (typeof element?.checkVisibility === "function" ? element.checkVisibility() : true);
    const target = [quickChatTrigger.current, launcherRef.current, barNewChatRef.current].find(shown);
    target?.focus({ preventScroll: true });
  }, [restoreQuickChatFocus]);
  const { collapsed, toggle } = useSidebar();
  const disconnected = useRealtimeDisconnected();
  const menuButton = useRef<HTMLButtonElement>(null);
  const mainRef = useRef<HTMLElement>(null);
  const previousPathname = useRef(pathname);
  const restoreMenuFocus = useRef(false);
  const drawerId = useId();
  const navId = useId();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [leaveOpen, setLeaveOpen] = useState(false);
  const [lastPathname, setLastPathname] = useState(pathname);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [createDraft, setCreateDraft] = useState<InitialIssueDraft | undefined>();
  const [lastWorkspaceId, setLastWorkspaceId] = useState(workspace.id);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [workspaceContextMenu, setWorkspaceContextMenu] = useState<WorkspaceContextMenuState | null>(null);
  const serverUrl = usePublicServerUrl();
  const { status: copyLinkStatus, copy: copyLink } = useCopy(2000);
  const settingsRoot = paths.settings(workspace.slug);

  if (workspace.id !== lastWorkspaceId) {
    setLastWorkspaceId(workspace.id);
    setCreateOpen(false);
    setCreateDraft(undefined);
  }

  if (pathname !== lastPathname) {
    setLastPathname(pathname);
    setDrawerOpen(false);
    setShortcutsOpen(false);
    setWorkspaceContextMenu(null);
  }

  useLayoutEffect(() => {
    const previous = previousPathname.current;
    previousPathname.current = pathname;
    if (previous !== pathname && !matchesSection(previous, settingsRoot) && !matchesSection(pathname, settingsRoot)) {
      window.scrollTo?.(0, 0);
      if (mainRef.current) mainRef.current.scrollTop = 0;
    }
  }, [pathname, settingsRoot]);

  useLayoutEffect(() => {
    if (!drawerOpen) {
      if (restoreMenuFocus.current) {
        restoreMenuFocus.current = false;
        menuButton.current?.focus();
      }
      return;
    }

    restoreMenuFocus.current = true;
    const desktop = window.matchMedia("(min-width: 48rem)");
    const closeOnDesktop = () => {
      if (desktop.matches) setDrawerOpen(false);
    };
    closeOnDesktop();
    desktop.addEventListener("change", closeOnDesktop);
    return () => desktop.removeEventListener("change", closeOnDesktop);
  }, [drawerOpen]);

  useEffect(() => {
    const chordTargets: Readonly<Record<string, (slug: string) => string>> = guest ? {
      i: paths.issues,
      n: paths.inbox,
      m: paths.myIssues,
      p: paths.projects,
      d: paths.docs,
      s: paths.settings,
    } : {
      i: paths.issues,
      n: paths.inbox,
      m: paths.myIssues,
      r: paths.myReviews,
      p: paths.projects,
      d: paths.docs,
      c: paths.chats,
      a: paths.agents,
      o: paths.dashboard,
      s: paths.settings,
    };

    function onCaptureKeyDown(event: KeyboardEvent) {
      if (
        event.key === "Shift" ||
        event.key === "Control" ||
        event.key === "Alt" ||
        event.key === "Meta"
      ) {
        return;
      }

      if (event.key === "?") {
        if (shouldIgnorePageShortcut(event, { allowShift: true })) return;
        clearGlobalChord();
        event.preventDefault();
        event.stopImmediatePropagation();
        restoreMenuFocus.current = false;
        setDrawerOpen(false);
        setPaletteOpen(false);
        setShortcutsOpen(true);
        return;
      }

      if (isGlobalChordPending()) {
        if (shouldIgnorePageShortcut(event)) {
          clearGlobalChord();
          return;
        }
        const secondKey = event.key.toLowerCase();
        const targetFn = Object.hasOwn(chordTargets, secondKey) ? chordTargets[secondKey] : undefined;
        if (targetFn) {
          clearGlobalChord();
          event.preventDefault();
          event.stopImmediatePropagation();
          restoreMenuFocus.current = false;
          setDrawerOpen(false);
          push(targetFn(workspace.slug));
          return;
        }
        if (secondKey === "g") {
          armGlobalChord(GLOBAL_CHORD_TIMEOUT_MS);
          event.preventDefault();
          return;
        }
        clearGlobalChord();
        return;
      }

      if (!shouldIgnorePageShortcut(event) && event.key.toLowerCase() === "g") {
        armGlobalChord(GLOBAL_CHORD_TIMEOUT_MS);
        event.preventDefault();
      }
    }

    window.addEventListener("keydown", onCaptureKeyDown, true);
    return () => {
      window.removeEventListener("keydown", onCaptureKeyDown, true);
      clearGlobalChord();
    };
  }, [push, workspace.slug, guest]);

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (event.isComposing || event.altKey || event.shiftKey || !(event.metaKey || event.ctrlKey)) return;
      if (event.key.toLowerCase() !== "k") return;
      event.preventDefault();
      // The drawer is modal too; it must not steal focus back once the palette opens.
      restoreMenuFocus.current = false;
      setDrawerOpen(false);
      setPaletteOpen(open => !open);
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const onChatsRoute = matchesSection(pathname, paths.chats(workspace.slug));
  const toggleQuickChat = quickChat?.toggleDrawer;
  useEffect(() => {
    // The full chat workbench already is the conversation surface, so the shortcut stays out of its way there.
    if (!toggleQuickChat || onChatsRoute) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.isComposing || event.altKey || event.shiftKey || !(event.metaKey || event.ctrlKey)) return;
      if (event.key.toLowerCase() !== "j") return;
      event.preventDefault();
      restoreMenuFocus.current = false;
      quickChatTrigger.current = null;
      setDrawerOpen(false);
      setPaletteOpen(false);
      toggleQuickChat?.();
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [toggleQuickChat, onChatsRoute]);

  const startNewQuickChat = quickChat?.startNewChat;
  useEffect(() => {
    // The chat pages handle this shortcut themselves by opening the new-chat picker in their list.
    if (!startNewQuickChat || onChatsRoute) return;
    function onKeyDown(event: KeyboardEvent) {
      if (!isNewChatShortcut(event)) return;
      event.preventDefault();
      restoreMenuFocus.current = false;
      quickChatTrigger.current = null;
      setDrawerOpen(false);
      setPaletteOpen(false);
      startNewQuickChat?.();
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [startNewQuickChat, onChatsRoute]);

  function openPalette() {
    restoreMenuFocus.current = false;
    setDrawerOpen(false);
    setPaletteOpen(true);
  }

  function openCreate(draft?: InitialIssueDraft) {
    restoreMenuFocus.current = false;
    setDrawerOpen(false);
    setPaletteOpen(false);
    setCreateDraft(draft);
    setCreateOpen(true);
  }

  function openShortcuts() {
    restoreMenuFocus.current = false;
    setDrawerOpen(false);
    setPaletteOpen(false);
    setShortcutsOpen(true);
  }

  function openQuickChat(options?: QuickChatOpenOptions) {
    setPaletteOpen(false);
    if (!onChatsRoute) {
      quickChat?.openDrawer(options);
      return;
    }
    if (options?.chatId) {
      push(paths.chat(workspace.slug, options.chatId));
      return;
    }
    if (options?.agentId || options?.chief) {
      const startForAgent = (agentId: string) => {
        if (createChatFromShell.isPending) return;
        void createChatFromShell
          .mutateAsync({ agent_id: agentId })
          .then(created => push(paths.chat(workspace.slug, created.id)))
          .catch(() => push(paths.chats(workspace.slug)));
      };
      if (options.agentId) {
        startForAgent(options.agentId);
      } else {
        void api
          .listAgents({ includeArchived: true }, { workspaceId: workspace.id })
          .then(res => {
            const chief = res.agents.find(agent => agent.isChiefOfStaff && agent.archivedAt === null);
            if (chief) startForAgent(chief.id);
            else push(paths.chats(workspace.slug));
          })
          .catch(() => push(paths.chats(workspace.slug)));
      }
      return;
    }
    push(paths.chats(workspace.slug));
  }

  function copyWorkspaceUrl(targetSlug: string) {
    void copyLink(`${serverUrl}${paths.issues(targetSlug)}`);
  }

  function handleWorkspaceContextMenu(event: ReactMouseEvent<HTMLElement>) {
    event.preventDefault();
    event.stopPropagation();
    let target: { name: string; slug: string } = { name: workspace.name, slug: workspace.slug };
    if (event.target instanceof Element) {
      const radio = event.target.closest('[role="menuitemradio"]');
      const labelText = radio?.textContent?.trim();
      if (labelText) {
        const matched = me.workspaces.find(item => labelText.includes(`${item.name} (${item.slug})`));
        if (matched) target = { name: matched.name, slug: matched.slug };
      }
    }
    const margin = 8;
    const viewportWidth = window.innerWidth || 1024;
    const viewportHeight = window.innerHeight || 768;
    const x = Math.min(Math.max(margin, event.clientX), Math.max(margin, viewportWidth - 232));
    const y = Math.min(Math.max(margin, event.clientY), Math.max(margin, viewportHeight - 228));
    setWorkspaceContextMenu({ x, y, workspace: target });
  }

  // Chat panes manage their own scrolling, so the page itself must not scroll.
  const fullHeight = onChatsRoute;
  const toggleLabel = t(collapsed ? "expandSidebar" : "collapseSidebar");
  const closeDrawer = () => setDrawerOpen(false);
  const closeOnNavigation: MouseEventHandler<HTMLElement> = event => {
    if (event.defaultPrevented && event.target instanceof Element && event.target.closest("a[href]")) closeDrawer();
  };

  return (
    // Fixed elements on the pages offset themselves by these insets to stay clear of the chrome: --shell-left-inset for the
    // sidebar, --shell-bottom-inset for the bottom bar, and --shell-launcher-inset for the floating quick chat button.
    <div className={`${fullHeight ? "flex h-dvh flex-col" : "min-h-dvh"} md:grid md:transition-[grid-template-columns] md:duration-(--duration-sheet) md:ease-(--ease-sheet) motion-reduce:transition-none ${collapsed
      ? "md:grid-cols-[3.5rem_minmax(0,1fr)] md:[--shell-left-inset:3.5rem]"
      : "md:grid-cols-[13.75rem_minmax(0,1fr)] md:[--shell-left-inset:13.75rem]"}
      ${quickChat ? "md:[--shell-bottom-inset:2rem]" : ""} ${quickChat && !onChatsRoute ? "max-md:[--shell-launcher-inset:3rem]" : ""}`}>
      <aside className={`border-b border-divider bg-chrome md:sticky md:top-0 md:z-30 md:flex md:h-dvh md:flex-col
        md:gap-4 md:overflow-y-auto md:border-r md:border-b-0 ${collapsed ? "md:px-2 md:py-3" : "md:p-3"}`}>
        <div
          onContextMenu={handleWorkspaceContextMenu}
          className={`flex min-h-12 items-center gap-2 px-4 md:min-h-8 md:px-0 ${collapsed ? "md:flex-col md:gap-2" : "md:pl-1"}`}
        >
          <span aria-hidden="true" className="flex size-[1.625rem] shrink-0 items-center justify-center rounded-md bg-action text-xs font-semibold text-on-action select-none">
            {monogramOf(workspace.name)}
          </span>
          <p className={`min-w-0 flex-1 truncate text-body font-semibold tracking-tight text-ink ${collapsed ? "md:sr-only" : ""}`}>{workspace.name}</p>
          <Menu
            label={t("workspaceSwitchMenu")}
            icon={<>{inviteCount > 0 && <Badge className="tabular-nums">{inviteCount}</Badge>}<ChevronsUpDownIcon /></>}
            description={inviteCount > 0 ? t("personalInvitesCount", { count: inviteCount }) : undefined}
            className={collapsed && !inviteCount ? "md:hidden" : "shrink-0"}
            triggerClassName={`${inviteCount ? "min-h-7! gap-1! px-1!" : "size-7! px-0!"} text-muted hover:text-ink`}
            panelClassName="w-64"
            items={[
              ...me.workspaces.map(item => ({
                id: `ws-${item.id}`,
                group: t("workspaceSwitchGroup"),
                label: item.name,
                description: `(${item.slug})`,
                selected: item.id === workspace.id,
                onSelect: () => {
                  if (item.slug !== workspace.slug) push(paths.workspace(item.slug));
                },
              })),
              ...invitations.invites.map(invite => ({
                id: `invite-${invite.id}`,
                group: t("personalInvitesTitle"),
                label: invite.workspaceName,
                description: personalInviteRole(invite),
                disabled: invitations.busy,
                submenu: [
                  { id: `accept-${invite.id}`, label: t("inviteAccept"), onSelect: () => void invitations.accept(invite.id) },
                  { id: `decline-${invite.id}`, label: t("inviteDecline"), onSelect: () => invitations.decline(invite.id) },
                ],
              })),
              ...(invitations.query.isError ? [{
                id: "retry-invitations", group: t("personalInvitesTitle"), label: t("retry"),
                description: errorMessage(invitations.query.error), onSelect: () => void invitations.query.refetch(),
              }] : []),
              ...(guest ? [{
                id: "leave-workspace",
                group: t("workspaceManageGroup"),
                label: t("memberLeaveWorkspace"),
                onSelect: () => setLeaveOpen(true),
              }] : [
                {
                  id: "manage-general",
                  group: t("workspaceManageGroup"),
                  label: t("workspaceActionGeneral"),
                  onSelect: () => push(paths.settingsGeneral(workspace.slug)),
                },
                {
                  id: "manage-members",
                  group: t("workspaceManageGroup"),
                  label: t("workspaceActionMembers"),
                  onSelect: () => push(paths.members(workspace.slug)),
                },
                {
                  id: "manage-workflows",
                  group: t("workspaceManageGroup"),
                  label: t("workspaceActionWorkflows"),
                  onSelect: () => push(paths.settingsWorkflows(workspace.slug)),
                },
              ]),
              ...(serverUrl ? [{
                id: "manage-copy-link",
                group: t("workspaceManageGroup"),
                label: t("workspaceActionCopyLink"),
                onSelect: () => copyWorkspaceUrl(workspace.slug),
              }] : []),
              {
                id: "new-workspace",
                label: t("workspaceCreateNew"),
                onSelect: () => push(paths.onboarding()),
              },
            ]}
          />
          <IconButton ref={menuButton} className="size-9! md:hidden"
            aria-label={t("openNavMenu")} aria-expanded={drawerOpen} aria-controls={drawerOpen ? drawerId : undefined}
            aria-haspopup="dialog" onClick={() => setDrawerOpen(true)}>
            <MenuIcon />
          </IconButton>
          <IconButton size="sm" className="max-md:hidden"
            aria-label={toggleLabel} title={toggleLabel} aria-expanded={!collapsed} aria-controls={navId} onClick={toggle}>
            {collapsed ? <ExpandSidebarIcon /> : <CollapseSidebarIcon />}
          </IconButton>
        </div>
        {invitations.error && <Callout tone="warning" role="alert">{invitations.error}</Callout>}
        {drawerOpen ? (
          <Drawer id={drawerId} label={t("navMenu")} closeLabel={t("closeNavMenu")} onClose={closeDrawer}>
            <ShellNav id={navId} collapsed={false} unreadChatCount={chatSummary?.unreadCount ?? 0} onClick={closeOnNavigation} onCloseDrawer={closeDrawer}
              onOpenSearch={openPalette} onOpenCreate={openCreate} onOpenShortcuts={openShortcuts} />
          </Drawer>
        ) : (
          <div className="hidden flex-1 flex-col gap-4 md:flex">
            <ShellNav id={navId} collapsed={collapsed} unreadChatCount={chatSummary?.unreadCount ?? 0} onOpenSearch={openPalette} onOpenCreate={openCreate} onOpenShortcuts={openShortcuts} />
          </div>
        )}
      </aside>
      {/* Scrolling pages keep extra bottom room so their last row can clear the floating quick-chat launcher or the bottom bar. */}
      <main ref={mainRef} className={`relative min-w-0 ${fullHeight
        ? "flex min-h-0 flex-1 flex-col overflow-hidden md:h-[calc(100dvh-var(--shell-bottom-inset,0px))]"
        : "px-5 pt-5 pb-20 md:px-8 md:pt-6"}`}>
        <div aria-live="polite" className="pointer-events-none absolute inset-x-5 top-0 z-30 md:inset-x-8">
          {disconnected && <p className={`rounded-control bg-warning-surface px-3 py-2 text-caption text-warning-ink ${topBannerEnterClassName}`}>
            {t("realtimeDisconnected")}
          </p>}
          {copyLinkStatus === "copied" && (
            <p role="status" className={`mt-1 inline-flex rounded-control border border-divider bg-surface px-3 py-1.5 text-caption text-ink shadow-(--shadow-popover) ${topBannerEnterClassName}`}>
              {t("workspaceLinkCopied")}
            </p>
          )}
        </div>
        <CreateIssueProvider value={openCreate}>{children}</CreateIssueProvider>
      </main>
      {leaveOpen && <MemberDepartureDialog member={{ userId: me.user.id, name: me.user.name }} onClose={() => setLeaveOpen(false)} />}
      {workspaceContextMenu && (
        <WorkspaceContextMenu
          key={`${workspaceContextMenu.workspace.slug}:${workspaceContextMenu.x}:${workspaceContextMenu.y}`}
          state={workspaceContextMenu}
          guest={guest}
          onClose={() => setWorkspaceContextMenu(null)}
          onNavigate={push}
          onCopyLink={serverUrl ? copyWorkspaceUrl : undefined}
        />
      )}
      {quickChat && (
        <BottomBar quickChat={quickChat} showQuickChat={!onChatsRoute} collapsed={collapsed} chatSummary={chatSummary}
          newChatRef={barNewChatRef} onTrigger={rememberQuickChatTrigger} />
      )}
      {quickChat && !onChatsRoute && (quickChat.open
        ? <Suspense fallback={<OverlayLoading />}><QuickChatDrawer quickChat={quickChat} /></Suspense>
        : <QuickChatLauncher ref={launcherRef} quickChat={quickChat} runningCount={chatSummary?.runningCount ?? 0}
          onTrigger={rememberQuickChatTrigger} />)}
      {paletteOpen && (
        <Suspense fallback={<OverlayLoading />}>
          <CommandPalette onClose={() => setPaletteOpen(false)} onCreateIssue={openCreate}
            onOpenQuickChat={quickChat ? openQuickChat : undefined} />
        </Suspense>
      )}
      {createOpen && (
        <Suspense fallback={<OverlayLoading />}>
          <GlobalCreateIssue
            initialDraft={createDraft}
            onClose={() => {
              setCreateOpen(false);
              setCreateDraft(undefined);
            }}
          />
        </Suspense>
      )}
      {shortcutsOpen && (
        <Suspense fallback={<OverlayLoading />}><KeyboardShortcutsDialog onClose={() => setShortcutsOpen(false)} /></Suspense>
      )}
    </div>
  );
}
