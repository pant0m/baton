import { refreshInbox } from "@baton/core/inbox";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";

export function useInboxSnoozeWake(workspaceId: string, nextWakeAt: string | null | undefined) {
  const client = useQueryClient();
  useEffect(() => {
    if (!nextWakeAt) return;
    // PostgreSQL keeps microseconds, while Date.parse rounds down to milliseconds.
    const deadline = Date.parse(nextWakeAt) + 1;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false, refreshing = false;
    function check() {
      if (stopped || refreshing) return;
      clearTimeout(timer);
      const remaining = deadline - Date.now();
      if (remaining > 0) {
        timer = setTimeout(check, Math.min(remaining, 2_147_483_647));
        return;
      }
      refreshing = true;
      void refreshInbox(client, workspaceId).finally(() => {
        refreshing = false;
        // Retry if the server still reports this deadline or the read failed.
        if (!stopped) timer = setTimeout(check, 5_000);
      });
    }
    const visible = () => { if (document.visibilityState === "visible") check(); };
    check();
    window.addEventListener("focus", check);
    document.addEventListener("visibilitychange", visible);
    return () => {
      stopped = true;
      clearTimeout(timer);
      window.removeEventListener("focus", check);
      document.removeEventListener("visibilitychange", visible);
    };
  }, [client, workspaceId, nextWakeAt]);
}
