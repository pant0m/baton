"use client";

import { matchesSection, paths } from "@baton/core";
import { Button, CloseIcon, DisclosureChevron, IconButton, Input, NavTabs, PanelDialog } from "@baton/ui";
import { Suspense, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { t, useLanguage } from "../i18n";
import { useDesktopBridge } from "../platform/desktop-bridge";
import { useQuickChat } from "../platform/quick-chat";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { NavigationLink, NavigationProvider, useNavigation, type NavigationAdapter } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import {
  getSettingsSections, settingsSection, type SettingsSection, type SettingsSectionKey, type SettingsView,
} from "./settings-sections";

const defaultSection: SettingsSectionKey = "general";
const guestDefaultSection: SettingsSectionKey = "profile";

/** Maps a settings path to what the dialog shows; undefined when the path is outside settings. Unknown pages fall back to the default section. */
export function settingsViewOf(slug: string, pathname: string, hasDesktop = false, guest = false): SettingsView | undefined {
  const root = paths.settings(slug);
  if (!matchesSection(pathname, root)) return undefined;
  const path = pathname.replace(/\/+$/u, "");
  const section = getSettingsSections(hasDesktop, guest).find(item => item.href(slug) === path);
  if (section) return { section: section.key };
  if (guest) return { section: guestDefaultSection };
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
  if (!items.length) return null;
  return (
    <div className="grid gap-1">
      {title !== undefined && <p className="px-2.5 pb-1 text-dense font-medium tracking-wider text-muted uppercase">{title}</p>}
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
  useLanguage();
  const { slug } = useWorkspace();
  const { pathname, push } = useNavigation();
  const hasDesktop = useDesktopBridge() !== null;
  const guest = useIsGuest();
  const sections = getSettingsSections(hasDesktop, guest);
  const view = settingsViewOf(slug, pathname, hasDesktop, guest) ?? { section: guest ? guestDefaultSection : defaultSection };
  const current = settingsSection(view.section);
  const sidebar = useRef<HTMLElement>(null);
  const body = useRef<HTMLDivElement>(null);

  const [filter, setFilter] = useState("");
  const [filterSection, setFilterSection] = useState(current.key);
  if (filterSection !== current.key) {
    setFilterSection(current.key);
    setFilter("");
  }
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const advancedId = useId();
  const query = filter.trim().toLowerCase();
  const matches = sections.filter(section =>
    t(section.labelKey).toLowerCase().includes(query) || section.keywords.toLowerCase().includes(query));
  const advanced = matches.filter(section => section.tier === "advanced");
  const forceExpanded = current.tier === "advanced" || query !== "";
  const expanded = forceExpanded || advancedOpen;

  useLayoutEffect(() => {
    const aside = sidebar.current;
    const sidebarVisible = aside !== null &&
      (window.matchMedia?.("(min-width: 48rem)").matches ?? true) &&
      window.getComputedStyle(aside).display !== "none";
    const activeLink = sidebarVisible
      ? aside.querySelector<HTMLAnchorElement>('a[aria-current="page"]')
      : null;
    if (activeLink) activeLink.focus();
    else body.current?.focus({ preventScroll: true });
  }, [current.key]);

  useLayoutEffect(() => {
    if (body.current) body.current.scrollTop = 0;
  }, [pathname]);

  return (
    <PanelDialog label={t("settings")} onClose={onClose}>
      <aside ref={sidebar} className="hidden w-56 shrink-0 flex-col gap-4 overflow-y-auto border-r border-divider bg-chrome p-3 md:flex">
        <h2 className="px-2.5 pt-1.5 text-heading font-semibold tracking-tight">{t("settings")}</h2>
        <Input type="search" aria-label={t("settingsFilter")} placeholder={t("settingsFilter")}
          value={filter} onChange={event => setFilter(event.currentTarget.value)} />
        <nav aria-label={t("settingsNav")} className="grid gap-4">
          <SectionGroup slug={slug} items={matches.filter(section => section.tier === "core" && section.group === "basics")} />
          <SectionGroup slug={slug} title={t("settingsGroupWorkspace")}
            items={matches.filter(section => section.tier === "core" && section.group === "workspace")} />
          {advanced.length > 0 && (
            <div className="grid gap-1">
              <Button size="sm" variant="ghost" className="w-full justify-between" aria-expanded={expanded}
                aria-controls={advancedId} disabled={forceExpanded} onClick={() => setAdvancedOpen(!advancedOpen)}>
                {t("settingsGroupAdvanced")}
                <DisclosureChevron expanded={expanded} className="size-4" />
              </Button>
              <div id={advancedId} hidden={!expanded} className="transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">
                <SectionGroup slug={slug} items={advanced} />
              </div>
            </div>
          )}
          {matches.length === 0 && <p role="status" className="px-2.5 text-caption text-muted">{t("settingsFilterEmpty")}</p>}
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
  const guest = useIsGuest();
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
    const view = settingsPath === undefined ? undefined : settingsViewOf(slug, settingsPath, hasDesktop, guest);
    const pathname = view && !view.workflow ? settingsSection(view.section).href(slug) : settingsPath;
    return { ...navigation, pathname: pathname ?? navigation.pathname, search: onRoute ? navigation.search : "" };
  }, [navigation, settingsPath, onRoute, slug, hasDesktop, guest]);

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
