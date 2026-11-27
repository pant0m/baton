"use client";

import { matchesSection, paths } from "@baton/core";
import {
  BadgeRibbonIcon, BotIcon, Button, Callout, ChecklistIcon, CollapseSidebarIcon, ConnectorIcon,
  Drawer, ExpandSidebarIcon, FlowchartIcon, KeyIcon, LogoutIcon, MenuIcon, ProjectBoardIcon,
  SpeechIcon, StatusListIcon, TeamIcon, TerminalIcon,
} from "@baton/ui";
import { useId, useLayoutEffect, useRef, useState, type MouseEventHandler, type ReactNode } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { tSquads } from "../i18n/zh-squads";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useRealtimeDisconnected } from "../platform/realtime";
import { useAuth } from "./auth-guard";
import { Pins } from "./pins";
import { useSidebar } from "./sidebar-provider";
import { useWorkspace } from "./workspace-guard";

const navItems = [
  { key: "issues", href: paths.issues, label: t("issues"), icon: ChecklistIcon },
  { key: "projects", href: paths.projects, label: t("projects"), icon: ProjectBoardIcon },
  { key: "agents", href: paths.agents, label: t("agents"), icon: BotIcon },
  { key: "squads", href: paths.squads, label: tSquads("navSquads"), icon: TeamIcon },
  { key: "chats", href: paths.chats, label: tSquads("navChats"), icon: SpeechIcon },
  { key: "skills", href: paths.skills, label: t("skills"), icon: BadgeRibbonIcon },
  { key: "runtimes", href: paths.runtimes, label: t("runtimes"), icon: TerminalIcon },
  { key: "statuses", href: paths.settingsStatuses, label: t("statuses"), icon: StatusListIcon },
  { key: "workflows", href: paths.settingsWorkflows, label: t("workflows"), icon: FlowchartIcon },
  { key: "tokens", href: paths.settingsTokens, label: t("tokens"), icon: KeyIcon },
  { key: "mcpSettings", href: paths.mcpSettings, label: t("mcpSettings"), icon: ConnectorIcon },
];
const settingsStart = navItems.findIndex(item => item.key === "statuses");

function ShellNav({ id, collapsed, onClick }: {
  id: string;
  collapsed: boolean;
  onClick?: MouseEventHandler<HTMLElement>;
}) {
  const { me, logout } = useAuth();
  const workspace = useWorkspace();
  const statusesLink = useRef<HTMLAnchorElement>(null);

  function renderLink({ key, href, label, icon: Glyph }: typeof navItems[number]) {
    return (
      <NavigationLink key={key} ref={key === "statuses" ? statusesLink : undefined} href={href(workspace.slug)}
        variant="nav" match="section" title={collapsed ? label : undefined}>
        <span className={`flex items-center gap-2 ${collapsed ? "justify-center" : ""}`}>
          <Glyph />
          <span className={collapsed ? "sr-only" : undefined}>{label}</span>
        </span>
      </NavigationLink>
    );
  }

  return (
    <>
      <nav id={id} className="min-w-0 flex-1" aria-label={t("workspaceNav")} onClick={onClick}>
        <div className="mb-4 grid gap-1">{navItems.slice(0, settingsStart).map(renderLink)}</div>
        {!collapsed && <>
          <Pins key={workspace.id} followingLink={statusesLink} />
          <h2 className="mb-2 px-3 text-caption font-medium text-muted">{t("settings")}</h2>
        </>}
        <ul className="grid gap-1">
          {navItems.slice(settingsStart).map(item => <li key={item.key}>{renderLink(item)}</li>)}
        </ul>
      </nav>
      <div className="grid min-w-0 justify-items-start gap-2 border-t border-divider pt-3">
        {!collapsed && <p className="max-w-full wrap-break-word text-caption text-muted">{me.user.name}</p>}
        {logout.isError && <Callout tone="warning" role="alert">{errorMessage(logout.error)}</Callout>}
        <Button variant="ghost" loading={logout.isPending} onClick={() => logout.mutate()}
          aria-label={collapsed ? t("logout") : undefined} title={collapsed ? t("logout") : undefined}
          className={collapsed ? "h-10 w-full px-0!" : undefined}>
          <LogoutIcon />
          {!collapsed && t("logout")}
        </Button>
      </div>
    </>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  const workspace = useWorkspace();
  const { pathname } = useNavigation();
  const { collapsed, toggle } = useSidebar();
  const disconnected = useRealtimeDisconnected();
  const menuButton = useRef<HTMLButtonElement>(null);
  const restoreMenuFocus = useRef(false);
  const drawerId = useId();
  const navId = useId();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [lastPathname, setLastPathname] = useState(pathname);

  if (pathname !== lastPathname) {
    setLastPathname(pathname);
    setDrawerOpen(false);
  }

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

  // Chat panes manage their own scrolling, so the page itself must not scroll.
  const fullHeight = matchesSection(pathname, paths.chats(workspace.slug));
  const toggleLabel = t(collapsed ? "expandSidebar" : "collapseSidebar");
  const closeDrawer = () => setDrawerOpen(false);
  const closeOnNavigation: MouseEventHandler<HTMLElement> = event => {
    if (event.defaultPrevented && event.target instanceof Element && event.target.closest("a[href]")) closeDrawer();
  };

  return (
    <div className={`${fullHeight ? "flex h-dvh flex-col" : "min-h-dvh"} md:grid ${collapsed ? "md:grid-cols-[4rem_minmax(0,1fr)]" : "md:grid-cols-[14rem_minmax(0,1fr)]"}`}>
      <aside className={`border-b border-divider bg-surface md:sticky md:top-0 md:flex md:h-dvh md:flex-col
        md:gap-4 md:overflow-y-auto md:border-r md:border-b-0 ${collapsed ? "md:p-3" : "md:p-4"}`}>
        <div className="flex min-h-[52px] items-center justify-between gap-2 px-4 md:min-h-0 md:px-0">
          <p className={`min-w-0 truncate text-heading font-semibold ${collapsed ? "md:sr-only" : ""}`}>{workspace.name}</p>
          <Button ref={menuButton} variant="ghost" className="size-10 shrink-0 px-0! md:hidden"
            aria-label={t("openNavMenu")} aria-expanded={drawerOpen} aria-controls={drawerOpen ? drawerId : undefined}
            aria-haspopup="dialog" onClick={() => setDrawerOpen(true)}>
            <MenuIcon />
          </Button>
          <Button variant="ghost" className="size-10 shrink-0 px-0! max-md:hidden"
            aria-label={toggleLabel} title={toggleLabel} aria-expanded={!collapsed} aria-controls={navId} onClick={toggle}>
            {collapsed ? <ExpandSidebarIcon /> : <CollapseSidebarIcon />}
          </Button>
        </div>
        {drawerOpen ? (
          <Drawer id={drawerId} label={t("navMenu")} closeLabel={t("closeNavMenu")} onClose={closeDrawer}>
            <ShellNav id={navId} collapsed={false} onClick={closeOnNavigation} />
          </Drawer>
        ) : (
          <div className="hidden flex-1 flex-col gap-4 md:flex">
            <ShellNav id={navId} collapsed={collapsed} />
          </div>
        )}
      </aside>
      <main className={`relative min-w-0 ${fullHeight
        ? "flex min-h-0 flex-1 flex-col overflow-hidden md:h-dvh"
        : "p-5 md:p-10"}`}>
        <div aria-live="polite" className="pointer-events-none absolute inset-x-5 top-0 z-30 md:inset-x-10">
          {disconnected && <p className="rounded-control bg-warning-surface px-3 py-2 text-caption text-warning-ink">
            {t("realtimeDisconnected")}
          </p>}
        </div>
        {children}
      </main>
    </div>
  );
}
