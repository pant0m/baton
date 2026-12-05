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
const IssuePropertiesPage = lazy(() =>
  import("./issue-properties-page").then(({ IssuePropertiesPage }) => ({ default: IssuePropertiesPage })),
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

function IssuePropertiesIcon() {
  return (
    <Icon>
      <rect x="3.5" y="4.5" width="5" height="5" rx="1" />
      <path d="M11.5 7h9" />
      <rect x="3.5" y="14.5" width="5" height="5" rx="1" />
      <path d="M11.5 17h9" />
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
  | "general" | "members" | "security" | "statuses" | "labels" | "issueTypes" | "issueProperties" | "workflows" | "code" | "mcpSettings" | "plugins" | "quickActions" | "autopilots" | "webhooks" | "usage"
  | "desktop" | "profile" | "notifications" | "tokens" | "appearance";

export type SettingsView = { section: SettingsSectionKey; workflow?: "new" | { id: string } };

export type SettingsSection = (
  | { tier: "core"; group: "basics" | "workspace" }
  | { tier: "advanced" }
) & {
  key: SettingsSectionKey;
  href: (slug: string) => string;
  labelKey: MessageKey;
  /** Search terms shared by the settings sidebar and command palette. */
  keywords: string;
  icon: () => ReactNode;
  render: (view: SettingsView) => ReactNode;
};

const settingsKeywords = () => `settings ${t("settingsKeywords")}`;
const issueKeywords = () => `${t("settingsGroupIssues")} ${settingsKeywords()}`;
const agentKeywords = () => `${t("settingsGroupAgents")} ${settingsKeywords()}`;
const connectionKeywords = () => `${t("settingsGroupConnections")} ${settingsKeywords()}`;
const accessKeywords = () => `${t("settingsGroupAccess")} ${settingsKeywords()}`;

/**
 * The single list of settings sections. It drives the dialog's navigation and content and the command palette's
 * settings entries. The sidebar groups entries while preserving their relative order within each group.
 */
export const SETTINGS_SECTIONS: readonly SettingsSection[] = [
  {
    key: "general", tier: "core", group: "basics", href: paths.settingsGeneral, labelKey: "settingsGeneral", icon: SlidersIcon,
    get keywords() { return `general workspace name ${t("settingsGeneralKeywords")} ${settingsKeywords()}`; }, render: () => <GeneralSettingsPage />,
  },
  {
    key: "profile", tier: "core", group: "basics", href: paths.settingsProfile, labelKey: "settingsProfile", icon: UserIcon,
    get keywords() { return `profile account name language timezone ${t("settingsProfileKeywords")} ${settingsKeywords()}`; }, render: () => <ProfileSettingsPage />,
  },
  {
    key: "appearance", tier: "core", group: "basics", href: paths.settingsAppearance, labelKey: "appearance", icon: PaletteIcon,
    get keywords() { return `appearance theme ${settingsKeywords()}`; }, render: () => <AppearancePage />,
  },
  {
    key: "notifications", tier: "core", group: "basics", href: paths.settingsNotifications, labelKey: "settingsNotifications", icon: BellIcon,
    get keywords() { return `notifications alerts desktop mentions ${t("settingsNotificationsKeywords")} ${settingsKeywords()}`; }, render: () => <NotificationsSettingsPage />,
  },
  {
    key: "statuses", tier: "core", group: "workspace", href: paths.settingsStatuses, labelKey: "statuses", icon: StatusListIcon,
    get keywords() { return `statuses ${issueKeywords()}`; }, render: () => <StatusesPage />,
  },
  {
    key: "labels", tier: "advanced", href: paths.settingsLabels, labelKey: "labels", icon: TagIcon,
    get keywords() { return `labels tags ${issueKeywords()}`; }, render: () => <LabelsSettingsPage />,
  },
  {
    key: "issueTypes", tier: "advanced", href: paths.settingsIssueTypes, labelKey: "issueTypeCfgNav", icon: IssueTypesIcon,
    get keywords() { return `issue types templates custom fields bug research ${t("issueTypeCfgKeywords")} ${issueKeywords()}`; },
    render: () => <IssueTypesPage />,
  },
  {
    key: "issueProperties", tier: "advanced", href: paths.settingsIssueProperties, labelKey: "issuePropertiesNav", icon: IssuePropertiesIcon,
    get keywords() { return `issue properties custom fields ${t("issuePropertiesKeywords")} ${issueKeywords()}`; },
    render: () => <IssuePropertiesPage />,
  },
  {
    key: "workflows", tier: "core", group: "workspace", href: paths.settingsWorkflows, labelKey: "workflows", icon: FlowchartIcon,
    get keywords() { return `workflows ${issueKeywords()}`; },
    render: ({ workflow }) => {
      if (workflow === "new") return <WorkflowEditor key="new" />;
      return workflow ? <WorkflowEditor key={workflow.id} id={workflow.id} /> : <WorkflowsPage />;
    },
  },
  {
    key: "plugins", tier: "advanced", href: paths.settingsPlugins, labelKey: "settingsPlugins", icon: PluginPackageIcon,
    get keywords() { return `plugins harness templates hooks skills ${t("settingsPluginsKeywords")} ${agentKeywords()}`; }, render: () => <PluginsSettingsPage />,
  },
  {
    key: "mcpSettings", tier: "core", group: "workspace", href: paths.mcpSettings, labelKey: "mcpSettings", icon: ConnectorIcon,
    get keywords() { return `mcp servers connectors ${agentKeywords()}`; }, render: () => <MCPSettingsPage />,
  },
  {
    key: "quickActions", tier: "advanced", href: paths.settingsQuickActions, labelKey: "settingsQuickActions", icon: QuickBoltIcon,
    get keywords() { return `quick actions prompts shortcuts macros ${t("settingsQuickActionsKeywords")} ${agentKeywords()}`; }, render: () => <QuickActionsSettingsPage />,
  },
  {
    key: "autopilots", tier: "advanced", href: paths.settingsAutopilots, labelKey: "settingsAutopilots", icon: AutopilotClockIcon,
    get keywords() { return `autopilots cron schedule webhook automation ${t("settingsAutopilotsKeywords")} ${agentKeywords()}`; }, render: () => <AutopilotsPage />,
  },
  {
    key: "code", tier: "core", group: "workspace", href: paths.settingsCode, labelKey: "settingsCode", icon: CodeBranchIcon,
    get keywords() { return `code git github repository pr pull request ${t("settingsCodeKeywords")} ${connectionKeywords()}`; }, render: () => <CodeSettingsPage />,
  },
  {
    key: "webhooks", tier: "advanced", href: paths.settingsWebhooks, labelKey: "settingsWebhooks", icon: SpeechIcon,
    get keywords() { return `webhooks bots slack feishu telegram weixin im ${t("settingsWebhooksKeywords")} ${connectionKeywords()}`; }, render: () => <WebhooksPage />,
  },
  {
    key: "tokens", tier: "advanced", href: paths.settingsTokens, labelKey: "tokens", icon: KeyIcon,
    get keywords() { return `tokens api keys ${connectionKeywords()}`; }, render: () => <TokensPage />,
  },
  {
    key: "members", tier: "core", group: "workspace", href: paths.settingsMembers, labelKey: "settingsNavMembers", icon: TeamIcon,
    get keywords() { return `members team invites roles ${t("settingsMembersKeywords")} ${accessKeywords()}`; }, render: () => <MembersSettingsPage />,
  },
  {
    key: "security",
    tier: "advanced",
    href: (slug: string) => `/${slug}/settings/security`,
    labelKey: "settingsSecurity",
    icon: ShieldLockIcon,
    get keywords() { return `security encryption dek kms key rotation secrets redaction ${t("settingsSecurityKeywords")} ${accessKeywords()}`; },
    render: () => <SecuritySettingsPage />,
  },
  {
    key: "usage", tier: "core", group: "workspace", href: paths.settingsUsage, labelKey: "usage", icon: BarChartIcon,
    get keywords() { return `usage analytics cost ${settingsKeywords()}`; }, render: () => <UsagePage />,
  },
];

export const DESKTOP_SETTINGS_SECTION: SettingsSection = {
  key: "desktop",
  tier: "advanced",
  href: paths.settingsDesktop,
  labelKey: "settingsDesktop",
  icon: TerminalIcon,
  get keywords() { return `desktop client update daemon server ${t("settingsDesktopKeywords")} ${settingsKeywords()}`; },
  render: () => <DesktopSettingsPage />,
};

const DESKTOP_SETTINGS_SECTIONS: readonly SettingsSection[] = [...SETTINGS_SECTIONS, DESKTOP_SETTINGS_SECTION];

/** The sections about the signed-in person rather than the workspace; a guest sees only these. */
const PERSONAL_SETTINGS_SECTIONS: ReadonlySet<SettingsSectionKey> = new Set(["profile", "appearance", "notifications", "tokens", "desktop"]);

export function getSettingsSections(hasDesktop = false, guest = false): readonly SettingsSection[] {
  const sections = hasDesktop ? DESKTOP_SETTINGS_SECTIONS : SETTINGS_SECTIONS;
  return guest ? sections.filter(section => PERSONAL_SETTINGS_SECTIONS.has(section.key)) : sections;
}

export const settingsSections = getSettingsSections;

export function settingsSection(key: SettingsSectionKey): SettingsSection {
  return (key === "desktop" ? DESKTOP_SETTINGS_SECTION : SETTINGS_SECTIONS.find(section => section.key === key))!;
}
