import type { Comment } from "@baton/core";
import { Badge } from "@baton/ui";
import { t } from "../i18n";

export function CommentSteering({ steering }: { steering: Comment["steering"] }) {
  return steering.map(({ agentId, agentName, deliveredAt }) => (
    <span key={agentId} className="inline-flex flex-wrap items-center gap-1.5">
      <Badge tone="neutral">{t("commentSteeredTo", { name: agentName })}</Badge>
      <span aria-live="polite">{deliveredAt && t("commentSteerRead", { name: agentName })}</span>
    </span>
  ));
}
