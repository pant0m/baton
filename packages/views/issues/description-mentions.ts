import type { DocSummary, Member, ProjectListItem } from "@baton/core";
import { groupMentionOptions, type MentionEntityType, type UnifiedMentionOption } from "../shared/unified-composer-popover";

export const DESCRIPTION_MENTION_ORDER: readonly MentionEntityType[] = ["member", "project", "doc"];

/** Mention suggestions for an issue description, which addresses people and refers to projects and docs. */
export function descriptionMentionOptions(term: string, sources: {
  members: readonly Pick<Member, "userId" | "name" | "avatar">[];
  projects?: readonly Pick<ProjectListItem, "id" | "name">[];
  docs?: readonly Pick<DocSummary, "id" | "title" | "archivedAt">[];
}): UnifiedMentionOption[] {
  const needle = term.toLowerCase();
  const options: UnifiedMentionOption[] = [];
  for (const member of sources.members)
    if (member.name.toLowerCase().includes(needle))
      options.push({ type: "member", id: member.userId, name: member.name, avatar: member.avatar });
  for (const project of sources.projects ?? [])
    if (project.name.toLowerCase().includes(needle))
      options.push({ type: "project", id: project.id, name: project.name });
  for (const doc of sources.docs ?? [])
    if (!doc.archivedAt && doc.title.toLowerCase().includes(needle))
      options.push({ type: "doc", id: doc.id, name: doc.title });
  return groupMentionOptions(options, DESCRIPTION_MENTION_ORDER).flat;
}
