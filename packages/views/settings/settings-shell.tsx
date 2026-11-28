"use client";

import { matchesSection, paths } from "@baton/core";
import {
  BarChartIcon, ConnectorIcon, FlowchartIcon, KeyIcon, NavTabs, PaletteIcon, SlidersIcon, StatusListIcon, TagIcon, UserIcon,
} from "@baton/ui";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { NavigationLink, useNavigation } from "../platform/navigation";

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

const allSettingsItems = [...workspaceGroup, ...personalGroup] as const;

export function SettingsShell({ children }: { children: ReactNode }) {
  const { slug } = useWorkspace();
  const { pathname, push } = useNavigation();

  const tabItems = allSettingsItems.map(({ key, href, label, icon: Glyph }) => {
    const target = href(slug);
    return {
      key,
      label: t(label),
      href: target,
      active: matchesSection(pathname, target),
      icon: <Glyph />,
    };
  });

  return (
    <div className="mx-auto grid max-w-6xl min-w-0 gap-6 lg:grid-cols-[12rem_minmax(0,1fr)] lg:items-start lg:gap-7">
      <div className="grid gap-3 lg:hidden">
        <header className="grid gap-1">
          <h2 className="text-heading font-semibold tracking-tight">{t("settings")}</h2>
          <p className="text-caption text-muted">{t("settingsSubtitle")}</p>
        </header>
        <NavTabs items={tabItems} label={t("settingsNav")} onNavigate={push} />
      </div>

      <aside className="hidden lg:sticky lg:top-8 lg:grid lg:gap-4">
        <header className="grid gap-0.5 px-2.5">
          <h2 className="text-heading font-semibold tracking-tight">{t("settings")}</h2>
          <p className="text-caption text-muted">{t("settingsSubtitle")}</p>
        </header>
        <nav aria-label={t("settingsNav")} className="grid gap-4">
          <SettingsGroup title={t("settingsGroupWorkspace")} items={workspaceGroup} slug={slug} />
          <SettingsGroup title={t("settingsGroupPersonal")} items={personalGroup} slug={slug} />
        </nav>
      </aside>

      <div className="min-w-0">{children}</div>
    </div>
  );
}

function SettingsGroup({ title, items, slug }: {
  title: string;
  items: readonly (typeof allSettingsItems)[number][];
  slug: string;
}) {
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
