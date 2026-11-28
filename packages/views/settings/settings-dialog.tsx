"use client";

import { matchesSection, paths } from "@baton/core";
import {
  BarChartIcon, Button, CloseIcon, ConnectorIcon, FlowchartIcon, KeyIcon, NavTabs, PaletteIcon, PanelDialog, SlidersIcon,
  StatusListIcon, TagIcon, UserIcon,
} from "@baton/ui";
import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { LabelsSettingsPage } from "../labels/labels-settings-page";
import { useWorkspace } from "../layout/workspace-guard";
import { MCPSettingsPage } from "../mcp/mcp-settings-page";
import { NavigationLink, NavigationProvider, useNavigation, type NavigationAdapter } from "../platform/navigation";
import { AppearancePage } from "./appearance-page";
import { GeneralSettingsPage } from "./general-settings-page";
import { ProfileSettingsPage } from "./profile-settings-page";
import { StatusesPage } from "./statuses-page";
import { TokensPage } from "./tokens-page";
import { UsagePage } from "./usage-page";
import { WorkflowEditor } from "./workflow-editor";
import { WorkflowsPage } from "./workflows-page";

const workspaceGroup = [
  { key: "general", href: paths.settingsGeneral, label: "settingsGeneral", icon: SlidersIcon },
  { key: "statuses", href: paths.settingsStatuses, label: "statuses", icon: StatusListIcon },
  { key: "labels", href: paths.settingsLabels, label: "labels", icon: TagIcon },
  { key: "workflows", href: paths.settingsWorkflows, label: "workflows", icon: FlowchartIcon },
  { key: "mcpSettings", href: paths.mcpSettings, label: "mcpSettings", icon: ConnectorIcon },
  { key: "usage", href: paths.settingsUsage, label: "usage", icon: BarChartIcon },
] as const;

const personalGroup = [
  { key: "profile", href: paths.settingsProfile, label: "settingsProfile", icon: UserIcon },
  { key: "tokens", href: paths.settingsTokens, label: "tokens", icon: KeyIcon },
  { key: "appearance", href: paths.settingsAppearance, label: "appearance", icon: PaletteIcon },
] as const;

const sections = [...workspaceGroup, ...personalGroup] as const;
type Section = (typeof sections)[number];
// The settings root has always opened on the status library.
const defaultSection: Section["key"] = "statuses";

export type SettingsView = { section: Section["key"]; workflow?: "new" | { id: string } };

/** Maps a settings path to what the dialog shows; undefined when the path is outside settings. Unknown pages fall back to the default section. */
export function settingsViewOf(slug: string, pathname: string): SettingsView | undefined {
  const root = paths.settings(slug);
  if (!matchesSection(pathname, root)) return undefined;
  const path = pathname.replace(/\/+$/u, "");
  const section = sections.find(item => item.href(slug) === path);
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

function SectionContent({ view }: { view: SettingsView }) {
  switch (view.section) {
    case "general": return <GeneralSettingsPage />;
    case "statuses": return <StatusesPage />;
    case "labels": return <LabelsSettingsPage />;
    case "workflows":
      if (view.workflow === "new") return <WorkflowEditor key="new" />;
      return view.workflow ? <WorkflowEditor key={view.workflow.id} id={view.workflow.id} /> : <WorkflowsPage />;
    case "mcpSettings": return <MCPSettingsPage />;
    case "usage": return <UsagePage />;
    case "profile": return <ProfileSettingsPage />;
    case "tokens": return <TokensPage />;
    case "appearance": return <AppearancePage />;
  }
}

function SectionGroup({ title, items, slug }: { title: string; items: readonly Section[]; slug: string }) {
  return (
    <div className="grid gap-1">
      <p className="px-2.5 pb-1 text-[11px] font-medium tracking-wider text-muted/80 uppercase">{title}</p>
      <ul className="grid gap-0.5">
        {items.map(({ key, href, label, icon: Glyph }) => (
          <li key={key}>
            <NavigationLink href={href(slug)} variant="nav" match="section">
              <span className="flex items-center gap-2.5">
                <Glyph />
                <span>{t(label)}</span>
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
  const view = settingsViewOf(slug, pathname) ?? { section: defaultSection };
  const current = sections.find(item => item.key === view.section)!;
  const body = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    if (body.current) body.current.scrollTop = 0;
  }, [pathname]);

  return (
    <PanelDialog label={t("settings")} onClose={onClose}>
      <aside className="hidden w-56 shrink-0 flex-col gap-4 overflow-y-auto border-r border-divider bg-chrome p-3 md:flex">
        <h2 className="px-2.5 pt-1.5 text-heading font-semibold tracking-tight">{t("settings")}</h2>
        <nav aria-label={t("settingsNav")} className="grid gap-4">
          <SectionGroup title={t("settingsGroupWorkspace")} items={workspaceGroup} slug={slug} />
          <SectionGroup title={t("settingsGroupPersonal")} items={personalGroup} slug={slug} />
        </nav>
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-divider pr-2 pl-5 md:pl-7">
          <p className="min-w-0 truncate text-[13px] text-muted">
            {t("settings")}<span aria-hidden="true" className="px-1.5">/</span><span className="font-medium text-ink">{t(current.label)}</span>
          </p>
          <Button variant="ghost" size="sm" className="size-8 shrink-0 px-0!" aria-label={t("settingsClose")} title={t("settingsClose")}
            onClick={onClose}>
            <CloseIcon />
          </Button>
        </header>
        <NavTabs className="shrink-0 px-3 md:hidden" label={t("settingsNav")} onNavigate={push}
          items={sections.map(({ key, href, label, icon: Glyph }) => ({
            key, label: t(label), href: href(slug), active: key === current.key, icon: <Glyph />,
          }))} />
        <div ref={body} role="region" aria-label={t(current.label)} className="min-h-0 flex-1 overflow-y-auto px-5 py-5 md:px-7 md:py-6">
          <SectionContent view={view} />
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
  const root = paths.settings(slug);
  const onRoute = matchesSection(outer.pathname, root);
  const [dialogPath, setDialogPath] = useState<string>();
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
    const view = settingsPath === undefined ? undefined : settingsViewOf(slug, settingsPath);
    const pathname = view && !view.workflow ? sections.find(item => item.key === view.section)!.href(slug) : settingsPath;
    return { ...navigation, pathname: pathname ?? navigation.pathname, search: onRoute ? navigation.search : "" };
  }, [navigation, settingsPath, onRoute, slug]);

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
