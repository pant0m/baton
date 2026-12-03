import { Menu } from "@baton/ui";
import type { ReactNode } from "react";
import { t } from "../i18n";

export default function CommentRecipientMenu({ label, icon, heading, note, prefixNote, busy, disabled, initialFocus, className, onNoteChange }: {
  label: string;
  icon: ReactNode;
  heading: string;
  note: boolean;
  prefixNote: boolean;
  busy: boolean;
  disabled: boolean;
  initialFocus: "first" | "last";
  className: string;
  onNoteChange: (note: boolean) => void;
}) {
  return <Menu label={label} icon={icon} initialFocus={initialFocus} disabled={disabled}
    className="min-w-0 max-w-full" triggerClassName={className} panelClassName="w-64 max-w-[calc(100vw-1rem)]"
    items={[
      { id: "start", label: t(busy ? "commentRecipientBusyOption" : "commentRecipientStartOption"), group: heading,
        selected: !note, disabled: prefixNote, onSelect: () => onNoteChange(false) },
      { id: "note", label: t("commentRecipientNoStart"), group: heading, selected: note, onSelect: () => onNoteChange(true) },
    ]} />;
}
