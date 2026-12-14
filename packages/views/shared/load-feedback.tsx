import { ApiError } from "@baton/core";
import { Button, Callout, type ButtonVariant } from "@baton/ui";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { NavigationLink } from "../platform/navigation";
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

/** The thing does not exist or the reader may not see it, so repeating the request cannot change the answer. */
function isUnavailable(error: unknown) {
  return error instanceof ApiError && (error.status === 403 || error.status === 404);
}

/**
 * Loading and failure state for a group of queries; retrying refetches only the failures a retry can fix.
 * A missing or forbidden page offers `back` instead of a retry.
 */
export function LoadFeedback({ queries, pending = false, back }: {
  queries: readonly LoadQuery[];
  pending?: boolean;
  back?: { href: string; label: string };
}) {
  const failed = queries.filter(query => query.isError);
  const retryable = failed.filter(query => !isUnavailable(query.error));
  const shown = retryable[0] ?? failed[0];
  if (shown && !retryable.length) return (
    <div className="grid justify-items-start gap-2">
      <Callout role="alert" tone="warning">{errorMessage(shown.error)}</Callout>
      {back && <NavigationLink href={back.href}>{back.label}</NavigationLink>}
    </div>
  );
  if (shown) return (
    <RetryCallout message={errorMessage(shown.error)} retrying={retryable.some(query => query.isFetching)}
      onRetry={() => { void Promise.all(retryable.map(query => query.refetch())); }} />
  );
  if (pending || queries.some(query => query.isPending)) {
    return (
      <p role="status" className="text-muted transition-opacity delay-150 duration-(--duration-overlay) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">
        {t("loading")}
      </p>
    );
  }
  return null;
}

export function OverlayLoading() {
  return (
    <p role="status" className="pointer-events-none fixed right-5 bottom-[calc(1.25rem+var(--shell-bottom-inset,0px))] z-40 rounded-control border border-divider bg-surface px-3 py-2 text-control text-muted shadow-(--shadow-popover) transition-opacity delay-150 duration-(--duration-overlay) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">
      {t("loading")}
    </p>
  );
}
