import { Button, Callout, type ButtonVariant } from "@baton/ui";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { errorMessage } from "./error-message";

/** A warning callout with a retry action underneath, for reads that failed and can be repeated. */
export function RetryCallout({ message, retrying = false, onRetry, variant = "ghost" }: {
  message: ReactNode;
  retrying?: boolean;
  onRetry: () => void;
  variant?: ButtonVariant;
}) {
  return (
    <div className="grid justify-items-start gap-2">
      <Callout role="alert" tone="warning">{message}</Callout>
      <Button variant={variant} loading={retrying} onClick={onRetry}>{t("retry")}</Button>
    </div>
  );
}

export type LoadQuery = {
  isPending: boolean;
  isError: boolean;
  isFetching: boolean;
  error: unknown;
  refetch: () => Promise<unknown>;
};

/** Loading and failure state for a group of queries; retrying refetches only the ones that failed. */
export function LoadFeedback({ queries, pending = false }: { queries: readonly LoadQuery[]; pending?: boolean }) {
  const failed = queries.filter(query => query.isError);
  const first = failed[0];
  if (first) return (
    <RetryCallout message={errorMessage(first.error)} retrying={failed.some(query => query.isFetching)}
      onRetry={() => { void Promise.all(failed.map(query => query.refetch())); }} />
  );
  if (pending || queries.some(query => query.isPending)) return <p role="status" className="text-muted">{t("loading")}</p>;
  return null;
}

export function OverlayLoading() {
  return (
    <p role="status" className="pointer-events-none fixed right-5 bottom-[calc(1.25rem+var(--shell-bottom-inset,0px))] z-40 rounded-control border border-divider bg-surface px-3 py-2 text-control text-muted shadow-(--shadow-popover)">
      {t("loading")}
    </p>
  );
}
