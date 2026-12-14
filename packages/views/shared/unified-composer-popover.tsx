import type { AgentWorkload } from "@baton/core";
import { isMarkdownLiteralAt, mentionTermAtCaret } from "@baton/editor/markdown-source";
import { Avatar, Badge, popoverEnterClassName, StatusDot } from "@baton/ui";
import { Fragment } from "react";
import { t, type MessageKey } from "../i18n";
import { AgentWorkloadBadges, workloadOptionLabel } from "./agent-workload";

export type MentionEntityType = "agent" | "squad" | "member" | "issue" | "project" | "workflow" | "doc" | "all";

type MentionGroup = MentionEntityType | "current-page" | "recent-pages";

export const DEFAULT_MENTION_GROUP_ORDER: readonly MentionEntityType[] = [
  "agent",
  "squad",
  "member",
  "issue",
  "project",
  "workflow",
  "doc",
];

export const mentionTypeLabels: Record<MentionEntityType, MessageKey> = {
  agent: "mentionAgent",
  squad: "mentionSquad",
  member: "mentionMember",
  all: "mentionMember",
  issue: "mentionIssue",
  project: "mentionProject",
  doc: "mentionDoc",
  workflow: "mentionWorkflow",
};

const mentionGroupLabels: Record<MentionGroup, MessageKey> = {
  ...mentionTypeLabels,
  "current-page": "chatMentionCurrentPage",
  "recent-pages": "chatMentionRecentPages",
};

export interface UnifiedMentionOption {
  type: MentionEntityType;
  group?: MentionGroup;
  id: string;
  name: string;
  /** Secondary text such as an issue identifier (`ACM-12`) or short hint. */
  secondary?: string;
  /** Label written inside `[@Label](mention://...)`; defaults to `name`. */
  insertLabel?: string;
  workload?: AgentWorkload;
  isChiefOfStaff?: boolean;
  /** Stored avatar of an agent or member; the picture falls back to one derived from the ID. */
  avatar?: string | null;
}

export interface SkillSlashOption {
  id: string;
  name: string;
  description: string;
}

export type ComposerTrigger =
  | { kind: "mention"; start: number; end: number; term: string }
  | { kind: "skill"; start: number; end: number; term: string };

export function escapeMentionLabel(name: string): string {
  return name.replace(/[\\[\]`]/g, "\\$&");
}

export function formatMentionMarkdown(option: Pick<UnifiedMentionOption, "type" | "id" | "name" | "insertLabel">): string {
  if (option.type === "doc") return `[doc](mention://doc/${option.id}) `;
  const label = escapeMentionLabel(option.insertLabel ?? option.name);
  return `[@${label}](mention://${option.type}/${option.id}) `;
}

export function detectComposerTrigger(
  value: string,
  selectionStart: number,
  selectionEnd: number,
  options: { allowSkill?: boolean } = {},
): ComposerTrigger | undefined {
  if (selectionStart !== selectionEnd) return undefined;
  const before = value.slice(0, selectionEnd);
  const term = mentionTermAtCaret(before);
  if (term !== undefined) {
    const start = selectionEnd - term.length - 1;
    if (!isMarkdownLiteralAt(value, start)) return { kind: "mention", start, end: selectionEnd, term };
  }
  if (options.allowSkill) {
    const skillMatch = /(?:^|\s)\/([^\s/]*)$/u.exec(before);
    if (skillMatch) {
      const term = skillMatch[1] ?? "";
      const start = selectionEnd - term.length - 1;
      if (!isMarkdownLiteralAt(value, start)) return { kind: "skill", start, end: selectionEnd, term };
    }
  }
  return undefined;
}

/** Orders mention options by group so visual groups and keyboard activeIndex stay in lockstep. */
export function groupMentionOptions(
  options: readonly UnifiedMentionOption[],
  groupOrder: readonly MentionGroup[] = DEFAULT_MENTION_GROUP_ORDER,
): { flat: UnifiedMentionOption[]; groups: { type: MentionGroup; items: { option: UnifiedMentionOption; index: number }[] }[] } {
  const buckets = new Map<MentionGroup, UnifiedMentionOption[]>();
  for (const type of groupOrder) buckets.set(type, []);
  for (const option of options) {
    const list = buckets.get(option.group ?? option.type);
    if (list) list.push(option);
  }
  const flat: UnifiedMentionOption[] = [];
  const groups: { type: MentionGroup; items: { option: UnifiedMentionOption; index: number }[] }[] = [];
  for (const type of groupOrder) {
    const list = buckets.get(type);
    if (!list || list.length === 0) continue;
    const items = list.map(option => {
      const index = flat.length;
      flat.push(option);
      return { option, index };
    });
    groups.push({ type, items });
  }
  return { flat, groups };
}

type MentionPopoverProps = {
  mode: "mention";
  id: string;
  options: readonly UnifiedMentionOption[];
  activeIndex: number;
  onSelect: (option: UnifiedMentionOption) => void;
  groupOrder?: readonly MentionGroup[];
  showGroups?: boolean;
  extended?: boolean;
  placement?: "above" | "below";
};

type SkillPopoverProps = {
  mode: "skill";
  id: string;
  skills: readonly SkillSlashOption[];
  activeIndex: number;
  onSelect: (skill: SkillSlashOption) => void;
  open?: boolean;
  placement?: "above" | "below";
};

export type UnifiedComposerPopoverProps = MentionPopoverProps | SkillPopoverProps;

export function UnifiedComposerPopover(props: UnifiedComposerPopoverProps) {
  const above = (props.placement ?? "below") === "above";
  const placementClass = `${above
    ? "bottom-full mb-1.5 shadow-(--shadow-popover)"
    : "top-full mt-1 shadow-(--shadow-popover)"} ${popoverEnterClassName({ origin: above ? "origin-bottom" : "origin-top", above })}`;

  if (props.mode === "skill") {
    const { id, skills, activeIndex, onSelect, open = false } = props;
    const visible = open || skills.length > 0;
    return (
      <>
        <span className="sr-only" role="status">
          {skills.length ? t("composerSkillCount", { count: skills.length }) : ""}
        </span>
        {visible && (
          <ul
            id={id}
            role="listbox"
            aria-label={t("composerSkillListLabel")}
            className={`absolute inset-x-0 z-20 max-h-60 overflow-auto rounded-panel border border-divider bg-surface p-1 ${placementClass}`}
          >
            {skills.length === 0 ? (
              <li role="presentation" className="px-3 py-2 text-caption text-muted">
                {t("composerSkillEmpty")}
              </li>
            ) : (
              skills.map((skill, index) => (
                <li
                  key={skill.id}
                  id={`${id}-${index}`}
                  role="option"
                  aria-selected={index === activeIndex}
                  aria-label={`/${skill.name} ${skill.description}`.trim()}
                  ref={node => {
                    if (index === activeIndex) node?.scrollIntoView?.({ block: "nearest" });
                  }}
                  className="grid cursor-pointer gap-0.5 rounded-control px-3 py-2 transition-colors hover:bg-surface-subtle aria-selected:bg-info-surface"
                  onMouseDown={event => event.preventDefault()}
                  onClick={() => onSelect(skill)}
                >
                  <span className="font-mono text-caption font-medium text-ink">/{skill.name}</span>
                  {skill.description && (
                    <span className="truncate text-caption text-muted">{skill.description}</span>
                  )}
                </li>
              ))
            )}
          </ul>
        )}
      </>
    );
  }

  const {
    id,
    options,
    activeIndex,
    onSelect,
    groupOrder = DEFAULT_MENTION_GROUP_ORDER,
    showGroups = true,
    extended = true,
  } = props;
  const { flat, groups } = groupMentionOptions(options, groupOrder);

  return (
    <>
      <span className="sr-only" role="status">
        {flat.length ? t(extended ? "mentionCount" : "issueMentionSuggestionCount", { count: flat.length }) : ""}
      </span>
      {flat.length > 0 && (
        <ul
          id={id}
          role="listbox"
          aria-label={extended ? t("mentionActors") : t("issueMentionMembers")}
          className={`absolute inset-x-0 z-20 max-h-64 overflow-auto rounded-panel border border-divider bg-surface p-1 ${placementClass}`}
        >
          {groups.map(group => (
            <Fragment key={group.type}>
              {showGroups && (
                <li
                  role="presentation"
                  className="px-2.5 pt-2 pb-1 text-dense font-semibold tracking-wide text-muted first:pt-1"
                >
                  {t(mentionGroupLabels[group.type])}
                </li>
              )}
              {group.items.map(({ option, index }) => {
                const typeLabel = t(mentionTypeLabels[option.type]);
                const baseLabel = option.secondary ? `${option.secondary} ${option.name}` : option.name;
                return (
                  <li
                    key={`${option.type}:${option.id}`}
                    id={`${id}-${index}`}
                    role="option"
                    aria-label={extended ? workloadOptionLabel(`${baseLabel} ${typeLabel}`, option.workload) : undefined}
                    aria-selected={index === activeIndex}
                    ref={node => {
                      if (index === activeIndex) node?.scrollIntoView?.({ block: "nearest" });
                    }}
                    className="flex cursor-pointer items-center justify-between gap-3 rounded-control px-2.5 py-1.5 transition-colors hover:bg-surface-subtle aria-selected:bg-info-surface"
                    onMouseDown={event => event.preventDefault()}
                    onClick={() => onSelect(option)}
                  >
                    <span className="flex min-w-0 items-center gap-2.5">
                      {(option.type === "agent" || option.type === "member" || option.type === "squad") && (
                        <Avatar name={option.name} kind={option.type} size="sm" avatar={option.avatar} seed={option.id}
                          isChiefOfStaff={option.isChiefOfStaff}
                          badge={option.type === "agent" && option.workload
                            ? <StatusDot tone={option.workload.online ? "online" : "offline"} />
                            : undefined} />
                      )}
                      {option.secondary && (
                        <span className="shrink-0 font-mono text-caption text-muted">{option.secondary}</span>
                      )}
                      <span className="min-w-0 truncate text-body text-ink">{option.name}</span>
                      {option.isChiefOfStaff && (
                        <Badge tone="info">{t("mentionChiefOfStaffBadge")}</Badge>
                      )}
                    </span>
                    {extended && (
                      <span className="flex shrink-0 flex-wrap items-center justify-end gap-1.5 text-caption text-muted">
                        {/* The group heading already names the kind; repeating it on every row is noise. */}
                        <span className={showGroups ? "sr-only" : undefined}>{typeLabel}</span>
                        <AgentWorkloadBadges workload={option.workload} />
                      </span>
                    )}
                  </li>
                );
              })}
            </Fragment>
          ))}
        </ul>
      )}
    </>
  );
}
