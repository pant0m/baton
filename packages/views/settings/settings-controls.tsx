import { ApiError } from "@baton/core";
import { Button, Callout, type SortableListLabels } from "@baton/ui";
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
