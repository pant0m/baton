import type { AgentWorkload } from "@baton/core";
import { AgentWorkloadBadges, workloadOptionLabel } from "../agents/agent-workload";
import { format, t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";

export type MentionOption = { type: "member" | "agent" | "squad"; id: string; name: string; workload?: AgentWorkload };

const labels = { member: "mentionMember", agent: "mentionAgent", squad: "mentionSquad" } as const;

export function MentionPopover({ id, options, activeIndex, onSelect, extended }: {
  id: string;
  options: readonly MentionOption[];
  activeIndex: number;
  onSelect: (option: MentionOption) => void;
  extended: boolean;
}) {
  return <>
    <span className="sr-only" role="status">{options.length
      ? format(extended ? tCollab("mentionCount") : t("issueMentionSuggestionCount"), { count: options.length }) : ""}</span>
    {options.length > 0 && <ul id={id} role="listbox"
      aria-label={extended ? tCollab("mentionActors") : t("issueMentionMembers")}
      className="absolute inset-x-0 top-full z-10 max-h-56 overflow-auto rounded-control border border-divider bg-surface p-1">
      {options.map((option, index) => <li key={`${option.type}:${option.id}`} id={`${id}-${index}`}
        role="option" aria-label={extended ? workloadOptionLabel(`${option.name} ${tCollab(labels[option.type])}`, option.workload) : undefined}
        aria-selected={index === activeIndex} ref={node => {
          if (index === activeIndex) node?.scrollIntoView?.({ block: "nearest" });
        }}
        className="flex cursor-pointer items-baseline justify-between gap-3 rounded-control px-3 py-2 aria-selected:bg-info-surface"
        onMouseDown={event => event.preventDefault()} onClick={() => onSelect(option)}>
        <span className="min-w-0 wrap-anywhere">{option.name}</span>
        {extended && <span className="flex flex-wrap items-center justify-end gap-1.5 text-caption text-muted">
          <span>{tCollab(labels[option.type])}</span>
          <AgentWorkloadBadges workload={option.workload} />
        </span>}
      </li>)}
    </ul>}
  </>;
}
