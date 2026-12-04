import type { Agent, Comment, Member } from "@baton/core";
import { Avatar, PinIcon } from "@baton/ui";
import { t } from "../i18n";
import { findById, findMember } from "../shared/actor-directory";
import { stripMarkdownPreview } from "../shared/markdown-preview";
import { actorLabel, IssueTime } from "./issue-display";

type Names = { members: readonly Member[]; membersReady: boolean; membersTruncated?: boolean; agents?: readonly Agent[] };

/** One row per pinned comment; each row links to the comment's anchor in the timeline. */
export function PinnedComments({ comments, members, membersReady, membersTruncated, agents }: Names & { comments: readonly Comment[] }) {
  if (comments.length === 0) return null;
  return <section aria-label={t("commentPinnedHeading")} className="grid gap-px rounded-panel border border-divider bg-surface-subtle/40 p-1">
    <ul className="grid gap-px">
      {comments.map(comment => {
        const author = actorLabel(comment.author, membersReady ? members : undefined, membersTruncated, agents);
        const agent = comment.author.type === "agent" ? findById(agents, comment.author.id) : undefined;
        const member = comment.author.type === "member" ? findMember(members, comment.author.id) : undefined;
        const preview = stripMarkdownPreview(comment.body);
        return <li key={comment.id}>
          <a href={`#comment-${comment.id}`} data-pinned-comment={comment.id}
            className="flex min-w-0 items-center gap-2 rounded-control px-2 py-1.5 text-caption text-muted transition-colors hover:bg-surface hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action">
            <PinIcon />
            <Avatar name={author} kind={comment.author.type === "agent" ? "agent" : "member"} avatar={agent?.avatar ?? member?.avatar}
              seed={comment.author.id} isChiefOfStaff={agent?.isChiefOfStaff} size="xs" />
            <span className="shrink-0 font-medium text-ink">{author}</span>
            <span className="min-w-0 flex-1 truncate">{preview}</span>
            <span className="shrink-0"><IssueTime value={comment.createdAt} /></span>
          </a>
        </li>;
      })}
    </ul>
  </section>;
}
