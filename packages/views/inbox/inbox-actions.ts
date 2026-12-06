import type { InboxTab } from "@baton/core";
import type { MenuItem } from "@baton/ui";

type MenuAction = Extract<MenuItem, { onSelect: unknown }>;
import { t } from "../i18n";

export type InboxActionsProps = {
  tab: InboxTab;
  unread: boolean;
  busy: boolean;
  onToggleRead: () => void;
  onSnooze: (until: string) => void;
  onPickSnooze: () => void;
  onArchive: () => void;
  onUnsnooze: () => void;
  /** Present when the member follows the row's issue without being responsible for it. */
  onUnsubscribeArchive?: () => void;
};

export function computeSnoozeUntil(preset: "1h" | "3h" | "tomorrow" | "nextWeek"): string {
  const now = new Date();
  if (preset === "1h") return new Date(now.getTime() + 60 * 60 * 1000).toISOString();
  if (preset === "3h") return new Date(now.getTime() + 3 * 60 * 60 * 1000).toISOString();
  const next = new Date(now);
  next.setDate(next.getDate() + (preset === "tomorrow" ? 1 : 7));
  next.setHours(9, 0, 0, 0);
  return next.toISOString();
}

export function snoozeMenuItems({ busy, onSnooze, onPickSnooze }: Pick<InboxActionsProps, "busy" | "onSnooze" | "onPickSnooze">, prefix = ""): MenuAction[] {
  return [
    { id: `${prefix}1h`, label: t("inboxSnooze1h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("1h")) },
    { id: `${prefix}3h`, label: t("inboxSnooze3h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("3h")) },
    { id: `${prefix}tomorrow`, label: t("inboxSnoozeTomorrow"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("tomorrow")) },
    { id: `${prefix}nextWeek`, label: t("inboxSnoozeNextWeek"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("nextWeek")) },
    { id: `${prefix}custom`, label: t("inboxSnoozeCustom"), disabled: busy, separatorBefore: true, onSelect: onPickSnooze },
  ];
}
