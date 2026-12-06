"use client";

import {
  notificationPreferencesQueryOptions, useUpdateNotificationPreferencesMutation,
  type NotificationPreferences,
} from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { SavedStatus, SettingsCard, ToggleSwitch } from "./settings-controls";

const preferenceItems: readonly {
  key: keyof NotificationPreferences;
  labelKey: MessageKey;
  descKey: MessageKey;
}[] = [
  { key: "desktopEnabled", labelKey: "notifDesktopEnabledLabel", descKey: "notifDesktopEnabledDesc" },
  { key: "runCompleted", labelKey: "notifRunCompletedLabel", descKey: "notifRunCompletedDesc" },
  { key: "runFailed", labelKey: "notifRunFailedLabel", descKey: "notifRunFailedDesc" },
  { key: "chatReplies", labelKey: "notifChatRepliesLabel", descKey: "notifChatRepliesDesc" },
  { key: "reviewRequested", labelKey: "notifReviewRequestedLabel", descKey: "notifReviewRequestedDesc" },
  { key: "commentMentions", labelKey: "notifCommentMentionsLabel", descKey: "notifCommentMentionsDesc" },
  { key: "issueAssigned", labelKey: "notifIssueAssignedLabel", descKey: "notifIssueAssignedDesc" },
];

export function NotificationsSettingsPage() {
  const api = useApi();
  const desktopBridge = useDesktopBridge();
  const desktopState = useDesktopState(desktopBridge);
  const query = useQuery(notificationPreferencesQueryOptions(api));
  const update = useUpdateNotificationPreferencesMutation(api);
  const [saved, setSaved] = useState(false);
  const [saveError, setSaveError] = useState<string>();
  const [syncingDesktop, setSyncingDesktop] = useState(false);
  const [desktopSynced, setDesktopSynced] = useState(false);
  const preferences = query.data;
  const desktopMismatch = Boolean(
    desktopBridge && desktopState && preferences && desktopState.notificationsEnabled !== preferences.desktopEnabled,
  );

  async function toggle(key: keyof NotificationPreferences, checked: boolean) {
    if (update.isPending) return;
    setSaved(false);
    setDesktopSynced(false);
    setSaveError(undefined);
    try {
      await update.mutateAsync({ [key]: checked });
      if (key === "desktopEnabled" && desktopBridge) {
        await desktopBridge.updateConfig({ notificationsEnabled: checked });
      }
      setSaved(true);
    } catch (cause) {
      setSaveError(errorMessage(cause));
    }
  }

  async function syncDesktopSwitch() {
    if (!desktopBridge || !preferences || syncingDesktop) return;
    setSyncingDesktop(true);
    setDesktopSynced(false);
    setSaveError(undefined);
    try {
      await desktopBridge.updateConfig({ notificationsEnabled: preferences.desktopEnabled });
      setDesktopSynced(true);
    } catch (cause) {
      setSaveError(errorMessage(cause));
    } finally {
      setSyncingDesktop(false);
    }
  }

  return (
    <section className="grid gap-6">
      <header className="grid gap-1.5">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsNotifications")}</h1>
        <p className="text-[13.5px] text-muted">{t("notificationsIntro")}</p>
      </header>
      <LoadFeedback queries={[query]} />
      {desktopMismatch && preferences && (
        <Callout tone="warning" role="status">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>
              {t(preferences.desktopEnabled ? "notifDesktopSyncOffWarning" : "notifDesktopSyncOnWarning")}
            </span>
            <Button
              variant="secondary"
              size="sm"
              loading={syncingDesktop}
              onClick={() => { void syncDesktopSwitch(); }}
            >
              {t("notifDesktopSyncAction")}
            </Button>
          </div>
        </Callout>
      )}
      {desktopSynced && !desktopMismatch && (
        <Callout tone="success" role="status">{t("notifDesktopSyncedNotice")}</Callout>
      )}
      {preferences && (
        <SettingsCard
          title={t("notificationsCardTitle")}
          description={t("notificationsCardIntro")}
          footer={<SavedStatus visible={saved} />}
        >
          {saveError && <Callout tone="warning" role="alert">{saveError}</Callout>}
          <ul className="divide-y divide-divider">
            {preferenceItems.map(({ key, labelKey, descKey }) => {
              const dimmed = key !== "desktopEnabled" && !preferences.desktopEnabled;
              return (
                <li
                  key={key}
                  className={`flex items-start justify-between gap-4 py-3.5 first:pt-0 last:pb-0 transition-opacity ${dimmed ? "opacity-65" : ""}`}
                >
                  <div className="grid min-w-0 gap-0.5">
                    <span className="text-body font-medium text-ink">{t(labelKey)}</span>
                    <span className="text-caption text-muted">{t(descKey)}</span>
                  </div>
                  <ToggleSwitch
                    label={t(labelKey)}
                    checked={preferences[key]}
                    disabled={update.isPending}
                    onChange={checked => { void toggle(key, checked); }}
                  />
                </li>
              );
            })}
          </ul>
        </SettingsCard>
      )}
    </section>
  );
}
