import { AvatarGroup } from "@baton/ui";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useLiveDescriptionVisitors } from "./live-description-presence";

/** The other people and agents in the issue's live description session. */
export function IssuePresenceChip({ issueId }: { issueId: string }) {
  const { me } = useAuth();
  const others = useLiveDescriptionVisitors(issueId).filter(visitor => visitor.id !== me.user.id);
  if (!others.length) return null;
  const names = others.map(visitor => visitor.name).join(", ");
  return (
    <span role="group" aria-label={t("issueLiveViewers", { names })} title={names} className="inline-flex items-center">
      <AvatarGroup
        size="xs"
        max={3}
        items={others.map(visitor => ({ key: visitor.id, name: visitor.name, kind: visitor.type, avatar: visitor.avatar }))}
      />
    </span>
  );
}
