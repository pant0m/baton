"use client";

import { paths } from "@baton/core";
import {
  BarChartIcon, ConnectorIcon, FlowchartIcon, KeyIcon, PaletteIcon, SlidersIcon, StatusListIcon, TagIcon, UserIcon,
} from "@baton/ui";
import type { ReactNode } from "react";
import { t, type MessageKey } from "../i18n";
import { LabelsSettingsPage } from "../labels/labels-settings-page";
import { MCPSettingsPage } from "../mcp/mcp-settings-page";
import { AppearancePage } from "./appearance-page";
import { GeneralSettingsPage } from "./general-settings-page";
import { ProfileSettingsPage } from "./profile-settings-page";
import { StatusesPage } from "./statuses-page";
import { TokensPage } from "./tokens-page";
import { UsagePage } from "./usage-page";
import { WorkflowEditor } from "./workflow-editor";
import { WorkflowsPage } from "./workflows-page";

export type SettingsSectionKey =
  | "general" | "statuses" | "labels" | "workflows" | "mcpSettings" | "usage" | "profile" | "tokens" | "appearance";

export type SettingsView = { section: SettingsSectionKey; workflow?: "new" | { id: string } };

export type SettingsSection = {
  key: SettingsSectionKey;
  group: "workspace" | "personal";
  href: (slug: string) => string;
  labelKey: MessageKey;
  /** Extra search terms for the command palette, besides the label. */
  keywords: string;
  icon: () => ReactNode;
  render: (view: SettingsView) => ReactNode;
};

const settingsKeywords = `settings ${t("settingsKeywords")}`;

/**
 * The single list of settings sections. It drives the dialog's navigation and content and the command palette's
 * settings entries; the order here is the order everywhere.
 */
export const SETTINGS_SECTIONS: readonly SettingsSection[] = [
  {
    key: "general", group: "workspace", href: paths.settingsGeneral, labelKey: "settingsGeneral", icon: SlidersIcon,
    keywords: `general workspace name ${t("settingsGeneralKeywords")} ${settingsKeywords}`, render: () => <GeneralSettingsPage />,
  },
  {
    key: "statuses", group: "workspace", href: paths.settingsStatuses, labelKey: "statuses", icon: StatusListIcon,
    keywords: `statuses ${settingsKeywords}`, render: () => <StatusesPage />,
  },
  {
    key: "labels", group: "workspace", href: paths.settingsLabels, labelKey: "labels", icon: TagIcon,
    keywords: `labels tags ${settingsKeywords}`, render: () => <LabelsSettingsPage />,
  },
  {
    key: "workflows", group: "workspace", href: paths.settingsWorkflows, labelKey: "workflows", icon: FlowchartIcon,
    keywords: `workflows ${settingsKeywords}`,
    render: ({ workflow }) => {
      if (workflow === "new") return <WorkflowEditor key="new" />;
      return workflow ? <WorkflowEditor key={workflow.id} id={workflow.id} /> : <WorkflowsPage />;
    },
  },
  {
    key: "mcpSettings", group: "workspace", href: paths.mcpSettings, labelKey: "mcpSettings", icon: ConnectorIcon,
    keywords: `mcp servers connectors ${settingsKeywords}`, render: () => <MCPSettingsPage />,
  },
  {
    key: "usage", group: "workspace", href: paths.settingsUsage, labelKey: "usage", icon: BarChartIcon,
    keywords: `usage analytics cost ${settingsKeywords}`, render: () => <UsagePage />,
  },
  {
    key: "profile", group: "personal", href: paths.settingsProfile, labelKey: "settingsProfile", icon: UserIcon,
    keywords: `profile account name ${t("settingsProfileKeywords")} ${settingsKeywords}`, render: () => <ProfileSettingsPage />,
  },
  {
    key: "tokens", group: "personal", href: paths.settingsTokens, labelKey: "tokens", icon: KeyIcon,
    keywords: `tokens api keys ${settingsKeywords}`, render: () => <TokensPage />,
  },
  {
    key: "appearance", group: "personal", href: paths.settingsAppearance, labelKey: "appearance", icon: PaletteIcon,
    keywords: `appearance theme ${settingsKeywords}`, render: () => <AppearancePage />,
  },
];

export function settingsSection(key: SettingsSectionKey): SettingsSection {
  return SETTINGS_SECTIONS.find(section => section.key === key)!;
}
