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
  get instructions() { return t("sortInstructions"); },
  get handleType() { return t("sortHandleType"); },
  pickedUp: name => t("sortPickedUp", { name }),
  position: (name, position, count) => t("sortPosition", { name, position, count }),
  dropped: name => t("sortDropped", { name }),
  canceled: name => t("sortCanceled", { name }),
};

const roleCopy = { owner: "roleOwner", admin: "roleAdmin", member: "roleMember", guest: "roleGuest" } as const;
const roleTones: Record<WorkspaceRole, BadgeTone> = { owner: "info", admin: "success", member: "neutral", guest: "accent" };

export function roleLabel(role: WorkspaceRole): string {
  return t(roleCopy[role]);
}

export function RoleBadge({ role }: { role: WorkspaceRole }) {
  return <Badge tone={roleTones[role]}>{roleLabel(role)}</Badge>;
}

export function SettingsCard({ title, description, children, footer, tone = "default" }: {
  title: string;
  description?: string;
  children: ReactNode;
  footer?: ReactNode;
  /** `danger` marks a card whose action cannot be undone. */
  tone?: "default" | "danger";
}) {
  const border = tone === "danger" ? "border-danger-ink/30" : "border-divider";
  return (
    <section className={`overflow-hidden rounded-panel border ${border} bg-surface shadow-(--shadow-card)`}>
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

export function ToggleSwitch({ checked, disabled, label, onChange }: {
  checked: boolean;
  disabled?: boolean;
  label: string;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className={`relative inline-flex shrink-0 items-center ${disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer"}`}>
      <input
        type="checkbox"
        role="switch"
        aria-label={label}
        aria-checked={checked}
        checked={checked}
        disabled={disabled}
        onChange={event => onChange(event.currentTarget.checked)}
        className="peer sr-only"
      />
      <span
        aria-hidden="true"
        className={`flex h-5 w-9 items-center rounded-full border p-0.5 transition-colors peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-action ${
          checked
            ? "border-action bg-action"
            : "border-control-border bg-surface-subtle"
        }`}
      >
        <span
          className={`size-3.5 rounded-full shadow-xs transition-transform ${
            checked
              ? "translate-x-4 bg-on-action"
              : "translate-x-0 bg-ink/50"
          }`}
        />
      </span>
    </label>
  );
}
