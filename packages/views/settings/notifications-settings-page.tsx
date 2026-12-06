"use client";

import {
  AutoArchiveLevels, notificationPreferencesQueryOptions, useUpdateNotificationPreferencesMutation,
  type AutoArchiveLevel, type NotificationPreferences,
} from "@baton/core";
import { Button, Callout, Field, Select } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { setInboxActionBarHidden, useInboxActionBarHidden } from "../shared/inbox-action-bar-preference";
import { SavedStatus, SettingsCard, ToggleSwitch } from "./settings-controls";

type NotificationSwitch = Exclude<keyof NotificationPreferences, "autoArchive">;

const autoArchiveLabels: Record<AutoArchiveLevel, MessageKey> = {
  never: "notifAutoArchiveNever",
  done: "notifAutoArchiveDone",
  done_or_trigger: "notifAutoArchiveDoneOrTrigger",
};

const preferenceItems: readonly {
  key: NotificationSwitch;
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

  const barHidden = useInboxActionBarHidden();
  const [inboxSaved, setInboxSaved] = useState(false);
  const [inboxError, setInboxError] = useState<string>();

  async function toggle(key: NotificationSwitch, checked: boolean) {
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

  async function changeAutoArchive(autoArchive: AutoArchiveLevel) {
    if (update.isPending) return;
    setInboxSaved(false);
    setInboxError(undefined);
    try {
      await update.mutateAsync({ autoArchive });
      setInboxSaved(true);
    } catch (cause) {
      setInboxError(errorMessage(cause));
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
      {preferences && (
        <SettingsCard title={t("inboxSettingsTitle")} footer={<SavedStatus visible={inboxSaved} />}>
          {inboxError && <Callout tone="warning" role="alert">{inboxError}</Callout>}
          <div className="grid gap-4">
            <Field label={t("notifAutoArchiveLabel")}>
              {control => <Select {...control} value={preferences.autoArchive} disabled={update.isPending}
                onChange={event => {
                  const level = AutoArchiveLevels.find(value => value === event.currentTarget.value);
                  if (level) void changeAutoArchive(level);
                }}>
                {AutoArchiveLevels.map(level => <option key={level} value={level}>{t(autoArchiveLabels[level])}</option>)}
              </Select>}
            </Field>
            <div className="flex items-start justify-between gap-4 border-t border-divider pt-3.5">
              <div className="grid min-w-0 gap-0.5">
                <span className="text-body font-medium text-ink">{t("inboxActionBarSettingLabel")}</span>
                <span className="text-caption text-muted">{t("inboxActionBarSettingDesc")}</span>
              </div>
              <ToggleSwitch label={t("inboxActionBarSettingLabel")} checked={!barHidden}
                onChange={checked => setInboxActionBarHidden(!checked)} />
            </div>
          </div>
        </SettingsCard>
      )}
    </section>
  );
}
