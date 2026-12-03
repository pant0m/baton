"use client";

import { matchesSection, paths } from "@baton/core";
import { CloseIcon, IconButton, NavTabs, PanelDialog } from "@baton/ui";
import { Suspense, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { t, type MessageKey } from "../i18n";
import { useDesktopBridge } from "../platform/desktop-bridge";
import { useQuickChat } from "../platform/quick-chat";
import { useWorkspace } from "../platform/workspace-guard";
import { NavigationLink, NavigationProvider, useNavigation, type NavigationAdapter } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import {
  getSettingsSections, settingsSection, type SettingsGroup, type SettingsSection, type SettingsSectionKey, type SettingsView,
} from "./settings-sections";

// The settings root has always opened on the status library.
const defaultSection: SettingsSectionKey = "statuses";
// The navigation's groups, in order. The first and the last carry no heading.
const groups: readonly { group: SettingsGroup; title?: MessageKey }[] = [
  { group: "basics" },
  { group: "issues", title: "settingsGroupIssues" },
  { group: "agents", title: "settingsGroupAgents" },
  { group: "connections", title: "settingsGroupConnections" },
  { group: "access", title: "settingsGroupAccess" },
  { group: "system" },
];

/** Maps a settings path to what the dialog shows; undefined when the path is outside settings. Unknown pages fall back to the default section. */
export function settingsViewOf(slug: string, pathname: string, hasDesktop = false): SettingsView | undefined {
  const root = paths.settings(slug);
  if (!matchesSection(pathname, root)) return undefined;
  const path = pathname.replace(/\/+$/u, "");
  const section = getSettingsSections(hasDesktop).find(item => item.href(slug) === path);
  if (section) return { section: section.key };
  const workflows = paths.settingsWorkflows(slug);
  const rest = path.startsWith(`${workflows}/`) ? path.slice(workflows.length + 1) : "";
  if (rest && !rest.includes("/")) {
    try {
      return { section: "workflows", workflow: rest === "new" ? "new" : { id: decodeURIComponent(rest) } };
    } catch {
      // A malformed escape is not a workflow ID.
    }
  }
  return { section: defaultSection };
}

function SectionGroup({ title, items, slug }: { title?: string; items: readonly SettingsSection[]; slug: string }) {
  return (
    <div className="grid gap-1">
      {title !== undefined && <p className="px-2.5 pb-1 text-dense font-medium tracking-wider text-muted/80 uppercase">{title}</p>}
      <ul className="grid gap-0.5">
        {items.map(({ key, href, labelKey, icon: Glyph }) => (
          <li key={key}>
            <NavigationLink href={href(slug)} variant="nav" match="section">
              <span className="flex items-center gap-2.5">
                <Glyph />
                <span>{t(labelKey)}</span>
              </span>
            </NavigationLink>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** The settings panel. It reads the section from the navigation context, which the provider points at the settings path. */
function SettingsDialog({ onClose }: { onClose: () => void }) {
  const { slug } = useWorkspace();
  const { pathname, push } = useNavigation();
  const hasDesktop = useDesktopBridge() !== null;
  const sections = getSettingsSections(hasDesktop);
  const view = settingsViewOf(slug, pathname, hasDesktop) ?? { section: defaultSection };
  const current = settingsSection(view.section);
  const sidebar = useRef<HTMLElement>(null);
  const body = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const aside = sidebar.current;
    const sidebarVisible = aside !== null &&
      (window.matchMedia?.("(min-width: 48rem)").matches ?? true) &&
      window.getComputedStyle(aside).display !== "none";
    const activeLink = sidebarVisible
      ? aside.querySelector<HTMLAnchorElement>('a[aria-current="page"]')
      : null;
    if (activeLink) activeLink.focus({ preventScroll: true });
    else body.current?.focus({ preventScroll: true });
  }, []);

  useLayoutEffect(() => {
    if (body.current) body.current.scrollTop = 0;
  }, [pathname]);

  return (
    <PanelDialog label={t("settings")} onClose={onClose}>
      <aside ref={sidebar} className="hidden w-56 shrink-0 flex-col gap-4 overflow-y-auto border-r border-divider bg-chrome p-3 md:flex">
        <h2 className="px-2.5 pt-1.5 text-heading font-semibold tracking-tight">{t("settings")}</h2>
        <nav aria-label={t("settingsNav")} className="grid gap-4">
          {groups.map(({ group, title }) => (
            <SectionGroup key={group} title={title && t(title)} slug={slug}
              items={sections.filter(section => section.group === group)} />
          ))}
        </nav>
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-divider pr-2 pl-5 md:pl-7">
          <p className="min-w-0 truncate text-control text-muted">
            {t("settings")}<span aria-hidden="true" className="px-1.5">/</span><span className="font-medium text-ink">{t(current.labelKey)}</span>
          </p>
          <IconButton aria-label={t("settingsClose")} title={t("settingsClose")}
            onClick={onClose}>
            <CloseIcon />
          </IconButton>
        </header>
        <NavTabs className="shrink-0 px-3 md:hidden" label={t("settingsNav")} onNavigate={push}
          items={sections.map(({ key, href, labelKey, icon: Glyph }) => ({
            key, label: t(labelKey), href: href(slug), active: key === current.key, icon: <Glyph />,
          }))} />
        <div ref={body} role="region" aria-label={t(current.labelKey)} tabIndex={-1} className="min-h-0 flex-1 overflow-y-auto px-5 py-5 outline-none md:px-7 md:py-6">
          <Suspense fallback={<LoadFeedback queries={[]} pending />}>
            {current.render(view)}
          </Suspense>
        </div>
      </div>
    </PanelDialog>
  );
}

const pathOf = (href: string) => href.split(/[?#]/u, 1)[0]!;

/**
 * Presents settings as a dialog over whatever page is open. Navigation to a settings path from anywhere below
 * opens the dialog (or switches its section) without changing the URL. A settings URL opened directly shows the
 * dialog for that section and keeps the URL in step with it; closing then leads to the board.
 */
export function SettingsDialogProvider({ children }: { children: ReactNode }) {
  const outer = useNavigation();
  const { slug } = useWorkspace();
  const hasDesktop = useDesktopBridge() !== null;
  const quickChat = useQuickChat();
  const quickChatOpen = quickChat?.open ?? false;
  const root = paths.settings(slug);
  const onRoute = matchesSection(outer.pathname, root);
  const [dialogPath, setDialogPath] = useState<string>();
  const [wasQuickChatOpen, setWasQuickChatOpen] = useState(quickChatOpen);
  if (quickChatOpen !== wasQuickChatOpen) {
    setWasQuickChatOpen(quickChatOpen);
    if (quickChatOpen && dialogPath !== undefined && !onRoute) setDialogPath(undefined);
  }
  const settingsPath = onRoute ? outer.pathname : dialogPath;

  const navigation = useMemo<NavigationAdapter>(() => {
    const go = (href: string, navigate: (href: string) => void) => {
      const inSettings = matchesSection(pathOf(href), root);
      if (inSettings && !onRoute) setDialogPath(pathOf(href));
      else {
        if (!inSettings) setDialogPath(undefined);
        navigate(href);
      }
    };
    return { ...outer, push: href => go(href, outer.push), replace: href => go(href, outer.replace) };
  }, [outer, root, onRoute]);
  const inside = useMemo<NavigationAdapter>(() => {
    // The settings root and unknown pages show the default section; report its path so its nav entry reads as current.
    const view = settingsPath === undefined ? undefined : settingsViewOf(slug, settingsPath, hasDesktop);
    const pathname = view && !view.workflow ? settingsSection(view.section).href(slug) : settingsPath;
    return { ...navigation, pathname: pathname ?? navigation.pathname, search: onRoute ? navigation.search : "" };
  }, [navigation, settingsPath, onRoute, slug, hasDesktop]);

  return (
    <NavigationProvider navigation={navigation}>
      {children}
      {settingsPath !== undefined && (
        <NavigationProvider navigation={inside}>
          <SettingsDialog onClose={() => {
            if (onRoute) outer.replace(paths.issues(slug));
            else setDialogPath(undefined);
          }} />
        </NavigationProvider>
      )}
    </NavigationProvider>
  );
}
