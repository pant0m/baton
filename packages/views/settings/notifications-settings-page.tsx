"use client";

import {
  notificationPreferencesQueryOptions, useUpdateNotificationPreferencesMutation,
  type NotificationPreferences,
} from "@baton/core";
import { Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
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
  { key: "reviewRequested", labelKey: "notifReviewRequestedLabel", descKey: "notifReviewRequestedDesc" },
  { key: "commentMentions", labelKey: "notifCommentMentionsLabel", descKey: "notifCommentMentionsDesc" },
  { key: "issueAssigned", labelKey: "notifIssueAssignedLabel", descKey: "notifIssueAssignedDesc" },
];

export function NotificationsSettingsPage() {
  const api = useApi();
  const query = useQuery(notificationPreferencesQueryOptions(api));
  const update = useUpdateNotificationPreferencesMutation(api);
  const [saved, setSaved] = useState(false);
  const [saveError, setSaveError] = useState<string>();
  const preferences = query.data;

  async function toggle(key: keyof NotificationPreferences, checked: boolean) {
    if (update.isPending) return;
    setSaved(false);
    setSaveError(undefined);
    try {
      await update.mutateAsync({ [key]: checked });
      setSaved(true);
    } catch (cause) {
      setSaveError(errorMessage(cause));
    }
  }

  return (
    <section className="grid gap-6">
      <header className="grid gap-1.5">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsNotifications")}</h1>
        <p className="text-[13.5px] text-muted">{t("notificationsIntro")}</p>
      </header>
      <LoadFeedback queries={[query]} />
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
