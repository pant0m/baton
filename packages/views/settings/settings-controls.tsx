import type { WorkspaceRole } from "@baton/core";
import { Badge, type BadgeTone, type SortableListLabels } from "@baton/ui";
import type { ReactNode } from "react";
import { errorMessage, validationField } from "../shared/error-message";
import { t } from "../i18n";

export type SettingsError = { message: string; field?: string };

export function settingsError(cause: unknown): SettingsError {
  const field = validationField(cause);
  return { field, message: field === "name" ? t("errorNameUnavailable") : errorMessage(cause) };
}

export const sortLabels: SortableListLabels = {
  drag: name => t("dragItem", { name }),
  up: name => t("moveUp", { name }),
  down: name => t("moveDown", { name }),
  instructions: t("sortInstructions"),
  handleType: t("sortHandleType"),
  pickedUp: name => t("sortPickedUp", { name }),
  position: (name, position, count) => t("sortPosition", { name, position, count }),
  dropped: name => t("sortDropped", { name }),
  canceled: name => t("sortCanceled", { name }),
};

const roleCopy = { owner: "roleOwner", admin: "roleAdmin", member: "roleMember" } as const;
const roleTones: Record<WorkspaceRole, BadgeTone> = { owner: "info", admin: "success", member: "neutral" };

export function RoleBadge({ role }: { role: WorkspaceRole }) {
  return <Badge tone={roleTones[role]}>{t(roleCopy[role])}</Badge>;
}

export function SettingsCard({ title, description, children, footer }: {
  title: string;
  description?: string;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <section className="overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
      <div className="grid gap-4 px-5 py-4">
        <header className="grid gap-0.5">
          <h2 className="text-heading font-semibold tracking-tight">{title}</h2>
          {description && <p className="text-caption text-muted">{description}</p>}
        </header>
        {children}
      </div>
      {footer && <div className="flex flex-wrap items-center justify-between gap-3 border-t border-divider bg-surface-subtle/50 px-5 py-2.5">
        {footer}
      </div>}
    </section>
  );
}

export function SavedStatus({ visible }: { visible: boolean }) {
  return <span role="status" className="text-caption text-success-ink">{visible ? t("saved") : ""}</span>;
}
