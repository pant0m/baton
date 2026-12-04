import { useCallback, useEffect, useState } from "react";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import type { EnabledGrant } from "../shared/live-sessions";
import { takeLiveTicket } from "../shared/live-tickets";

/** Reasons after which joining again may succeed without a reload. */
const RETRY_MS: Record<string, number> = { stale_epoch: 0, disconnected: 5000, sync_timeout: 5000 };

/**
 * Asks whether the issue's description is edited live. Without a grant, or
 * after the session ends, the description keeps its explicit edit flow.
 */
export function useLiveDescriptionGrant(issueId: string) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const [state, setState] = useState<{ issueId: string; grant: EnabledGrant }>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let cancelled = false;
    const prefetched = takeLiveTicket({ workspaceId, kind: "issue", id: issueId });
    (prefetched ? Promise.resolve(prefetched) : api.issueCollabTicket(issueId, { workspaceId })).then(
      ticket => {
        if (!cancelled) setState(ticket.enabled ? { issueId, grant: ticket } : undefined);
      },
      () => {
        if (!cancelled) setState(undefined);
      },
    );
    return () => {
      cancelled = true;
    };
  }, [api, workspaceId, issueId, attempt]);
  const [retry, setRetry] = useState<{ ms: number }>();
  useEffect(() => {
    if (!retry) return;
    const timer = setTimeout(() => setAttempt(n => n + 1), retry.ms);
    return () => clearTimeout(timer);
  }, [retry]);
  const end = useCallback((reason: string, retrySoon?: boolean) => {
    setState(undefined);
    // Left sessions just gave up their slots after a limit refusal.
    const ms = retrySoon ? 300 : RETRY_MS[reason];
    setRetry(ms === undefined ? undefined : { ms });
  }, []);
  return { grant: state?.issueId === issueId ? state.grant : undefined, end };
}
