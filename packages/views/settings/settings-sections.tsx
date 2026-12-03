"use client";

import { paths } from "@baton/core";
import {
  BarChartIcon, ConnectorIcon, FlowchartIcon, Icon, KeyIcon, PaletteIcon, SlidersIcon, SpeechIcon,
  StatusListIcon, TagIcon, TeamIcon, TerminalIcon, UserIcon,
} from "@baton/ui";
import { lazy, type ReactNode } from "react";
import { t, type MessageKey } from "../i18n";

const LabelsSettingsPage = lazy(() =>
  import("../labels/labels-settings-page").then(({ LabelsSettingsPage }) => ({ default: LabelsSettingsPage })),
);
const MCPSettingsPage = lazy(() =>
  import("../mcp/mcp-settings-page").then(({ MCPSettingsPage }) => ({ default: MCPSettingsPage })),
);
const AppearancePage = lazy(() =>
  import("./appearance-page").then(({ AppearancePage }) => ({ default: AppearancePage })),
);
const AutopilotsPage = lazy(() =>
  import("./autopilots-page").then(({ AutopilotsPage }) => ({ default: AutopilotsPage })),
);
const CodeSettingsPage = lazy(() =>
  import("./code-settings-page").then(({ CodeSettingsPage }) => ({ default: CodeSettingsPage })),
);
const DesktopSettingsPage = lazy(() =>
  import("./desktop-settings-page").then(({ DesktopSettingsPage }) => ({ default: DesktopSettingsPage })),
);
const GeneralSettingsPage = lazy(() =>
  import("./general-settings-page").then(({ GeneralSettingsPage }) => ({ default: GeneralSettingsPage })),
);
const IssueTypesPage = lazy(() =>
  import("./issue-types-page").then(({ IssueTypesPage }) => ({ default: IssueTypesPage })),
);
const MembersSettingsPage = lazy(() =>
  import("./members-settings-page").then(({ MembersSettingsPage }) => ({ default: MembersSettingsPage })),
);
const NotificationsSettingsPage = lazy(() =>
  import("./notifications-settings-page").then(({ NotificationsSettingsPage }) => ({ default: NotificationsSettingsPage })),
);
const PluginsSettingsPage = lazy(() =>
  import("./plugins-settings-page").then(({ PluginsSettingsPage }) => ({ default: PluginsSettingsPage })),
);
const ProfileSettingsPage = lazy(() =>
  import("./profile-settings-page").then(({ ProfileSettingsPage }) => ({ default: ProfileSettingsPage })),
);
const QuickActionsSettingsPage = lazy(() =>
  import("./quick-actions-settings-page").then(({ QuickActionsSettingsPage }) => ({ default: QuickActionsSettingsPage })),
);
const SecuritySettingsPage = lazy(() =>
  import("./security-settings-page").then(({ SecuritySettingsPage }) => ({ default: SecuritySettingsPage })),
);
const StatusesPage = lazy(() =>
  import("./statuses-page").then(({ StatusesPage }) => ({ default: StatusesPage })),
);
const TokensPage = lazy(() =>
  import("./tokens-page").then(({ TokensPage }) => ({ default: TokensPage })),
);
const UsagePage = lazy(() =>
  import("./usage-page").then(({ UsagePage }) => ({ default: UsagePage })),
);
const WebhooksPage = lazy(() =>
  import("./webhooks-page").then(({ WebhooksPage }) => ({ default: WebhooksPage })),
);
const WorkflowEditor = lazy(() =>
  import("./workflow-editor").then(({ WorkflowEditor }) => ({ default: WorkflowEditor })),
);
const WorkflowsPage = lazy(() =>
  import("./workflows-page").then(({ WorkflowsPage }) => ({ default: WorkflowsPage })),
);

function CodeBranchIcon() {
  return (
    <Icon>
      <circle cx="6.5" cy="6" r="2.25" />
      <circle cx="17.5" cy="6" r="2.25" />
      <circle cx="6.5" cy="18" r="2.25" />
      <path d="M6.5 8.25v7.5M17.5 8.25c0 4.25-11 3.25-11 7.5" />
    </Icon>
  );
}

function BellIcon() {
  return (
    <Icon>
      <path d="M6.5 10a5.5 5.5 0 1 1 11 0c0 4 1.5 5.5 2 6.5H4.5c.5-1 2-2.5 2-6.5Z" />
      <path d="M10 19a2 2 0 0 0 4 0" />
    </Icon>
  );
}

function PluginPackageIcon() {
  return (
    <Icon>
      <path d="m12 3 8 4.5v9L12 21l-8-4.5v-9L12 3Z" />
      <path d="m12 12 8-4.5M12 12v9M12 12 4 7.5" />
    </Icon>
  );
}

function QuickBoltIcon() {
  return (
    <Icon>
      <path d="M13 2 4.5 13.5h6.5L10 22l9.5-12H13l0-8Z" />
    </Icon>
  );
}

function AutopilotClockIcon() {
  return (
    <Icon>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 2" />
    </Icon>
  );
}

function IssueTypesIcon() {
  return (
    <Icon>
      <rect x="3.5" y="4" width="17" height="6" rx="1.5" />
      <rect x="3.5" y="14" width="10" height="6" rx="1.5" />
      <circle cx="17.5" cy="17" r="2.75" />
    </Icon>
  );
}

function ShieldLockIcon() {
  return (
    <Icon>
      <path d="M12 3 5 6v5.5c0 4.5 3 8.3 7 9.5 4-1.2 7-5 7-9.5V6l-7-3Z" />
      <rect x="9.5" y="11" width="5" height="4" rx="1" />
      <path d="M10.5 11V9.5a1.5 1.5 0 0 1 3 0V11" />
    </Icon>
  );
}

export type SettingsSectionKey =
  | "general" | "members" | "security" | "statuses" | "labels" | "issueTypes" | "workflows" | "code" | "mcpSettings" | "plugins" | "quickActions" | "autopilots" | "webhooks" | "usage"
  | "desktop" | "profile" | "notifications" | "tokens" | "appearance";

export type SettingsView = { section: SettingsSectionKey; workflow?: "new" | { id: string } };

/** Where a section sits in the navigation: "basics" opens the list and "system" closes it, both without a heading. */
export type SettingsGroup = "basics" | "issues" | "agents" | "connections" | "access" | "system";

export type SettingsSection = {
  key: SettingsSectionKey;
  group: SettingsGroup;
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
    key: "general", group: "basics", href: paths.settingsGeneral, labelKey: "settingsGeneral", icon: SlidersIcon,
    keywords: `general workspace name ${t("settingsGeneralKeywords")} ${settingsKeywords}`, render: () => <GeneralSettingsPage />,
  },
  {
    key: "profile", group: "basics", href: paths.settingsProfile, labelKey: "settingsProfile", icon: UserIcon,
    keywords: `profile account name ${t("settingsProfileKeywords")} ${settingsKeywords}`, render: () => <ProfileSettingsPage />,
  },
  {
    key: "appearance", group: "basics", href: paths.settingsAppearance, labelKey: "appearance", icon: PaletteIcon,
    keywords: `appearance theme ${settingsKeywords}`, render: () => <AppearancePage />,
  },
  {
    key: "notifications", group: "basics", href: paths.settingsNotifications, labelKey: "settingsNotifications", icon: BellIcon,
    keywords: `notifications alerts desktop mentions ${t("settingsNotificationsKeywords")} ${settingsKeywords}`, render: () => <NotificationsSettingsPage />,
  },
  {
    key: "statuses", group: "issues", href: paths.settingsStatuses, labelKey: "statuses", icon: StatusListIcon,
    keywords: `statuses ${settingsKeywords}`, render: () => <StatusesPage />,
  },
  {
    key: "labels", group: "issues", href: paths.settingsLabels, labelKey: "labels", icon: TagIcon,
    keywords: `labels tags ${settingsKeywords}`, render: () => <LabelsSettingsPage />,
  },
  {
    key: "issueTypes", group: "issues", href: paths.settingsIssueTypes, labelKey: "issueTypeCfgNav", icon: IssueTypesIcon,
    keywords: `issue types templates custom fields bug research ${t("issueTypeCfgKeywords")} ${settingsKeywords}`,
    render: () => <IssueTypesPage />,
  },
  {
    key: "workflows", group: "issues", href: paths.settingsWorkflows, labelKey: "workflows", icon: FlowchartIcon,
    keywords: `workflows ${settingsKeywords}`,
    render: ({ workflow }) => {
      if (workflow === "new") return <WorkflowEditor key="new" />;
      return workflow ? <WorkflowEditor key={workflow.id} id={workflow.id} /> : <WorkflowsPage />;
    },
  },
  {
    key: "plugins", group: "agents", href: paths.settingsPlugins, labelKey: "settingsPlugins", icon: PluginPackageIcon,
    keywords: `plugins harness templates hooks skills ${t("settingsPluginsKeywords")} ${settingsKeywords}`, render: () => <PluginsSettingsPage />,
  },
  {
    key: "mcpSettings", group: "agents", href: paths.mcpSettings, labelKey: "mcpSettings", icon: ConnectorIcon,
    keywords: `mcp servers connectors ${settingsKeywords}`, render: () => <MCPSettingsPage />,
  },
  {
    key: "quickActions", group: "agents", href: paths.settingsQuickActions, labelKey: "settingsQuickActions", icon: QuickBoltIcon,
    keywords: `quick actions prompts shortcuts macros ${t("settingsQuickActionsKeywords")} ${settingsKeywords}`, render: () => <QuickActionsSettingsPage />,
  },
  {
    key: "autopilots", group: "agents", href: paths.settingsAutopilots, labelKey: "settingsAutopilots", icon: AutopilotClockIcon,
    keywords: `autopilots cron schedule webhook automation ${t("settingsAutopilotsKeywords")} ${settingsKeywords}`, render: () => <AutopilotsPage />,
  },
  {
    key: "code", group: "connections", href: paths.settingsCode, labelKey: "settingsCode", icon: CodeBranchIcon,
    keywords: `code git github repository pr pull request ${t("settingsCodeKeywords")} ${settingsKeywords}`, render: () => <CodeSettingsPage />,
  },
  {
    key: "webhooks", group: "connections", href: paths.settingsWebhooks, labelKey: "settingsWebhooks", icon: SpeechIcon,
    keywords: `webhooks bots slack feishu telegram weixin im ${t("settingsWebhooksKeywords")} ${settingsKeywords}`, render: () => <WebhooksPage />,
  },
  {
    key: "tokens", group: "connections", href: paths.settingsTokens, labelKey: "tokens", icon: KeyIcon,
    keywords: `tokens api keys ${settingsKeywords}`, render: () => <TokensPage />,
  },
  {
    key: "members", group: "access", href: paths.settingsMembers, labelKey: "settingsNavMembers", icon: TeamIcon,
    keywords: `members team invites roles ${t("settingsMembersKeywords")} ${settingsKeywords}`, render: () => <MembersSettingsPage />,
  },
  {
    key: "security",
    group: "access",
    href: (slug: string) => `/${slug}/settings/security`,
    labelKey: "settingsSecurity",
    icon: ShieldLockIcon,
    keywords: `security encryption dek kms key rotation secrets redaction ${t("settingsSecurityKeywords")} ${settingsKeywords}`,
    render: () => <SecuritySettingsPage />,
  },
  {
    key: "usage", group: "system", href: paths.settingsUsage, labelKey: "usage", icon: BarChartIcon,
    keywords: `usage analytics cost ${settingsKeywords}`, render: () => <UsagePage />,
  },
];

export const DESKTOP_SETTINGS_SECTION: SettingsSection = {
  key: "desktop",
  group: "system",
  href: paths.settingsDesktop,
  labelKey: "settingsDesktop",
  icon: TerminalIcon,
  keywords: `desktop client update daemon server ${t("settingsDesktopKeywords")} ${settingsKeywords}`,
  render: () => <DesktopSettingsPage />,
};

const DESKTOP_SETTINGS_SECTIONS: readonly SettingsSection[] = [...SETTINGS_SECTIONS, DESKTOP_SETTINGS_SECTION];

export function getSettingsSections(hasDesktop = false): readonly SettingsSection[] {
  return hasDesktop ? DESKTOP_SETTINGS_SECTIONS : SETTINGS_SECTIONS;
}

export const settingsSections = getSettingsSections;

export function settingsSection(key: SettingsSectionKey): SettingsSection {
  return (key === "desktop" ? DESKTOP_SETTINGS_SECTION : SETTINGS_SECTIONS.find(section => section.key === key))!;
}
