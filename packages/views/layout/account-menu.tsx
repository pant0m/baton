"use client";

import type { ReactNode } from "react";
import { Avatar, Menu } from "@baton/ui";
import { t, useLanguage } from "../i18n";
import { useTheme } from "../platform/theme-provider";
import { themeOptions } from "../settings/appearance-page";

const languageOptions = [
  { value: "zh-CN", label: "languageSimplifiedChinese" },
  { value: "en", label: "languageEnglish" },
] as const;

type AccountUser = { id: string; name: string; email: string; avatar: string };

/** Opened from the account row at the bottom of the sidebar; mounted only while open. */
export default function AccountMenu({ id, user, trigger, onDismiss, onOpenProfile, onChangeLanguage, onOpenShortcuts, onSignOut }: {
  id: string;
  user: AccountUser;
  trigger: HTMLButtonElement;
  onDismiss: (restoreFocus: boolean) => void;
  onOpenProfile: () => void;
  onChangeLanguage: (language: string) => void;
  onOpenShortcuts: () => void;
  onSignOut: () => void;
}) {
  const language = useLanguage();
  const { theme, setTheme } = useTheme();
  const currentTheme = themeOptions.find(option => option.value === theme);
  const currentLanguage = languageOptions.find(option => option.value === language);

  const header: ReactNode = (
    <div className="flex min-w-0 items-center gap-2.5">
      <Avatar kind="member" size="sm" name={user.name} avatar={user.avatar} seed={user.id} />
      <div className="grid min-w-0">
        <p title={user.name} className="truncate text-control font-medium text-ink">{user.name}</p>
        <p title={user.email} className="truncate text-caption text-muted">{user.email}</p>
      </div>
    </div>
  );

  return (
    <Menu label={t("accountMenu", { name: user.name })} anchor={{ trigger, menuId: id }} header={header}
      panelClassName="w-64" onDismiss={onDismiss}
      items={[
        { id: "profile", label: t("settingsProfile"), onSelect: onOpenProfile },
        {
          id: "theme", label: t("appearanceTheme"), value: currentTheme ? t(currentTheme.label) : undefined,
          submenu: themeOptions.map(option => ({
            id: `theme-${option.value}`, label: t(option.label), selected: option.value === theme,
            onSelect: () => setTheme(option.value),
          })),
        },
        {
          id: "language", label: t("profileLanguage"), value: currentLanguage ? t(currentLanguage.label) : undefined,
          submenu: languageOptions.map(option => ({
            id: `language-${option.value}`, label: t(option.label), selected: option.value === language,
            onSelect: () => onChangeLanguage(option.value),
          })),
        },
        { id: "shortcuts", label: t("shortcutsDialogTitle"), onSelect: onOpenShortcuts },
        { id: "logout", label: t("logout"), separatorBefore: true, onSelect: onSignOut },
      ]}
    />
  );
}
