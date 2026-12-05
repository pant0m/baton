import { encodeActorKey, type Agent, type AssigneePick, type Member, type Squad } from "@baton/core";
import { Avatar, CheckIcon } from "@baton/ui";
import { t } from "../i18n";
import { findById, findMember } from "./actor-directory";
import { isSquadSelectable, useAssignable } from "./actor-options";

const MAX_RECENT_ASSIGNEE_CHIPS = 4;

type ResolvedAssigneeChip = {
  actorKey: string;
  pick: AssigneePick;
  label: string;
  avatar?: string | null;
  isChiefOfStaff?: boolean;
};

export function RecentAssigneeChips({
  recentPicks,
  selectedValue,
  members,
  agents,
  squads,
  disabled,
  onSelect,
}: {
  recentPicks?: readonly AssigneePick[];
  selectedValue: string;
  members?: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  disabled?: boolean;
  onSelect: (actorKey: string, pick: AssigneePick) => void;
}) {
  // A guest's picks from an earlier membership may name agents or squads.
  const assignableAgents = useAssignable(agents);
  const assignableSquads = useAssignable(squads);
  if (!recentPicks?.length) return null;

  const items: ResolvedAssigneeChip[] = [];
  const seen = new Set<string>();

  for (const pick of recentPicks) {
    if (items.length >= MAX_RECENT_ASSIGNEE_CHIPS) break;
    const actorKey = encodeActorKey(pick.type, pick.id);
    if (seen.has(actorKey)) continue;

    if (pick.type === "member") {
      const member = findMember(members, pick.id);
      if (!member) continue;
      seen.add(actorKey);
      items.push({
        actorKey,
        pick: { type: "member", id: member.userId },
        label: member.name,
        avatar: member.avatar,
      });
    } else if (pick.type === "agent") {
      const agent = findById(assignableAgents, pick.id);
      if (!agent || agent.archivedAt !== null) continue;
      seen.add(actorKey);
      items.push({
        actorKey,
        pick: { type: "agent", id: agent.id },
        label: agent.name,
        avatar: agent.avatar,
        isChiefOfStaff: agent.isChiefOfStaff,
      });
    } else if (pick.type === "squad") {
      const squad = findById(assignableSquads, pick.id);
      if (!squad || !isSquadSelectable(squad, agents)) continue;
      seen.add(actorKey);
      items.push({
        actorKey,
        pick: { type: "squad", id: squad.id },
        label: t("squadOptionLabel", { name: squad.name }),
      });
    }
  }

  if (items.length === 0) return null;

  return (
    <div role="group" aria-label={t("recentAssigneesLabel")} className="flex flex-wrap gap-1.5">
      {items.map(item => {
        const pressed = selectedValue === item.actorKey;
        return (
          <button
            key={item.actorKey}
            type="button"
            data-recent-assignee-chip={item.actorKey}
            aria-pressed={pressed}
            disabled={disabled}
            title={item.label}
            onClick={() => onSelect(item.actorKey, item.pick)}
            className={`inline-flex h-6 max-w-44 min-w-0 cursor-pointer items-center gap-1.5 rounded-full border px-2 text-caption leading-4 font-medium transition-colors
              focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-60 ${
              pressed
                ? "border-action/50 bg-info-surface text-info-ink ring-1 ring-action/20"
                : "border-divider bg-surface text-muted hover:border-border-strong hover:text-ink"
            }`}
          >
            <Avatar
              name={item.label}
              kind={item.pick.type}
              size="xs"
              avatar={item.avatar}
              seed={item.pick.id}
              isChiefOfStaff={item.isChiefOfStaff}
              className="scale-75 -ms-0.5"
            />
            <span className="truncate">{item.label}</span>
            {pressed && <span className="-me-0.5 shrink-0 [&_svg]:size-3"><CheckIcon /></span>}
          </button>
        );
      })}
    </div>
  );
}
