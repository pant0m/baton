import type { InboxTab } from "@baton/core";

export { computeSnoozeUntil, snoozeMenuItems } from "../shared/snooze-dialog";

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
