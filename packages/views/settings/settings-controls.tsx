import { ApiError } from "@baton/core";
import { Button, Callout, type SortableListLabels } from "@baton/ui";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";

export type SettingsError = { message: string; field?: string };

export function settingsError(cause: unknown): SettingsError {
  return {
    message: errorMessage(cause),
    field: cause instanceof ApiError && cause.code === "validation" ? cause.field : undefined,
  };
}

export function LoadFeedback({ query }: { query: {
  isPending: boolean;
  isError: boolean;
  isFetching: boolean;
  error: unknown;
  refetch: () => Promise<unknown>;
} }) {
  if (query.isPending) return <p role="status" className="text-muted">{t("loading")}</p>;
  if (!query.isError) return null;
  return (
    <div className="grid justify-items-start gap-2">
      <Callout role="alert" tone="warning">{errorMessage(query.error)}</Callout>
      <Button variant="ghost" loading={query.isFetching} onClick={() => { void query.refetch(); }}>{t("retry")}</Button>
    </div>
  );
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
