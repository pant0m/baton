import { commentRoutingPreviewQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

function skipReason(reason: string) {
  switch (reason) {
    case "note": return t("commentPreviewNote");
    case "backlog": return t("commentPreviewBacklog");
    case "archived_agent": return t("commentPreviewArchivedAgent");
    case "archived_squad": return t("commentPreviewArchivedSquad");
    case "squad_leader_unavailable": return t("commentPreviewUnavailableLeader");
    default: return t("commentPreviewUnknownReason");
  }
}

export function CommentRoutingPreview({ issueId, body, replyToId }: {
  issueId: string; body: string; replyToId?: string;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const [debouncedBody, setDebouncedBody] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setDebouncedBody(body), 350);
    return () => clearTimeout(timer);
  }, [body]);
  const current = !!body.trim() && body === debouncedBody;
  const preview = useQuery({
    ...commentRoutingPreviewQueryOptions(api, wsId, issueId, debouncedBody, replyToId),
    enabled: current,
  });
  const recipients = current && !preview.isError ? preview.data?.recipients.filter(row => row.type !== "unknown") ?? [] : [];
  const started = recipients.filter(row => row.outcome === "start").map(row => row.name);
  const busy = recipients.filter(row => row.outcome === "busy").map(row => row.name);
  const skipped = recipients.filter(row => row.outcome === "skipped").map(row =>
    t("commentPreviewRecipientReason", { name: row.name, reason: skipReason(row.reason) }));

  return <div aria-live="polite" className={started.length || busy.length || skipped.length ? "text-caption text-muted wrap-anywhere" : "sr-only"}>
    {started.length > 0 && <p>{t("commentPreviewStarts", { names: started.join("、") })}</p>}
    {busy.length > 0 && <p>{t("commentPreviewBusy", { names: busy.join("、") })}</p>}
    {skipped.length > 0 && <p>{t("commentPreviewSkipped", { names: skipped.join("、") })}</p>}
  </div>;
}
