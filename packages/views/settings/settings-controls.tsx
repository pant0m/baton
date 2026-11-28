import { ApiError, type WorkspaceRole } from "@baton/core";
import { Badge, Button, Callout, type BadgeTone, type SortableListLabels } from "@baton/ui";
import type { ReactNode } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";

export type SettingsError = { message: string; field?: string };

export function settingsError(cause: unknown): SettingsError {
  const field = cause instanceof ApiError && cause.code === "validation" ? cause.field : undefined;
  return { field, message: field === "name" ? t("errorNameUnavailable") : errorMessage(cause) };
}

type LoadQuery = {
  isPending: boolean;
  isError: boolean;
  isFetching: boolean;
  error: unknown;
  refetch: () => Promise<unknown>;
};

export function LoadFeedback({ queries, pending = false }: { queries: readonly LoadQuery[]; pending?: boolean }) {
  const failed = queries.filter(query => query.isError);
  const first = failed[0];
  if (first) return (
    <div className="grid justify-items-start gap-2">
      <Callout role="alert" tone="warning">{errorMessage(first.error)}</Callout>
      <Button variant="ghost" loading={failed.some(query => query.isFetching)} onClick={() => {
        void Promise.all(failed.map(query => query.refetch()));
      }}>{t("retry")}</Button>
    </div>
  );
  if (pending || queries.some(query => query.isPending)) return <p role="status" className="text-muted">{t("loading")}</p>;
  return null;
}

export const sortLabels: SortableListLabels = {
  drag: name => format(t("dragItem"), { name }),
  up: name => format(t("moveUp"), { name }),
  down: name => format(t("moveDown"), { name }),
  instructions: t("sortInstructions"),
  handleType: t("sortHandleType"),
  pickedUp: name => format(t("sortPickedUp"), { name }),
  position: (name, position, count) => format(t("sortPosition"), { name, position, count }),
  dropped: name => format(t("sortDropped"), { name }),
  canceled: name => format(t("sortCanceled"), { name }),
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
