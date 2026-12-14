"use client";

import { commentsQueryOptions, type Agent, type IssueDetail, type Member } from "@baton/core";
import { Badge, Button, Icon, popoverEnterClassName, prefersReducedMotion } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { stripMarkdownPreview } from "../shared/markdown-preview";
import { actorLabel } from "./issue-display";

function OutlineGlyph() {
  return (
    <Icon className="size-3.5 shrink-0">
      <path d="M4 6h16M4 12h12M4 18h9" />
    </Icon>
  );
}

type OutlineItem = {
  id: string;
  targetId: string;
  label: string;
  meta?: string;
};

function scrollToTarget(targetId: string) {
  const el = document.getElementById(targetId);
  el?.scrollIntoView?.({ behavior: prefersReducedMotion() ? "auto" : "smooth", block: "start" });
}

export function IssueOutlineToggle({
  issue,
  members,
  membersReady,
  membersTruncated,
  agents,
}: {
  issue: IssueDetail;
  members: readonly Member[];
  membersReady: boolean;
  membersTruncated?: boolean;
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const commentsQuery = useQuery(commentsQueryOptions(api, wsId, issue.id));

  const rootThreads = useMemo(() => {
    const comments = commentsQuery.data?.comments ?? [];
    const replyCounts = new Map<string, number>();
    const roots = [];
    for (const comment of comments) {
      if (comment.rootId) {
        if (!comment.deleted) replyCounts.set(comment.rootId, (replyCounts.get(comment.rootId) ?? 0) + 1);
      } else if (!comment.deleted) {
        roots.push(comment);
      }
    }
    return roots.map(root => {
      const author = actorLabel(root.author, membersReady ? members : undefined, membersTruncated, agents);
      const preview = stripMarkdownPreview(root.body) || author;
      const replies = replyCounts.get(root.id) ?? 0;
      return {
        id: `thread-${root.id}`,
        targetId: `comment-${root.id}`,
        label: preview,
        meta: replies > 0 ? `${author} · +${replies}` : author,
      };
    });
  }, [commentsQuery.data?.comments, members, membersReady, membersTruncated, agents]);

  useEffect(() => {
    setOpen(false);
  }, [issue.id]);

  useEffect(() => {
    if (!open) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") setOpen(false);
    }
    function onPointerDown(event: PointerEvent) {
      if (event.target instanceof Node && !containerRef.current?.contains(event.target)) {
        setOpen(false);
      }
    }
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("pointerdown", onPointerDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("pointerdown", onPointerDown);
    };
  }, [open]);

  if (issue.subIssueCount === 0 && rootThreads.length < 2) return null;

  const items: OutlineItem[] = [
    { id: "description", targetId: "issue-description", label: t("issueDescription") },
    ...(issue.subIssueCount > 0 ? [{
      id: "sub-issues",
      targetId: "issue-sub-issues",
      label: t("issueChildren"),
      meta: `${issue.subIssueDoneCount}/${issue.subIssueCount}`,
    }] : []),
    ...rootThreads,
  ];

  return (
    <div ref={containerRef} className="relative">
      <Button
        size="sm"
        variant={open ? "secondary" : "ghost"}
        aria-expanded={open}
        aria-label={t("issueOutlineToggle")}
        onClick={() => setOpen(prev => !prev)}
        className="gap-1.5 text-caption"
      >
        <OutlineGlyph />
        <span className="hidden sm:inline">{t("issueOutlineToggle")}</span>
        <Badge tone="neutral">{items.length}</Badge>
      </Button>

      {open && (
        <nav
          aria-label={t("issueOutlineTitle")}
          className={`absolute end-0 top-full z-40 mt-1.5 w-72 max-w-[calc(100vw-2rem)] rounded-panel border border-divider bg-surface p-2.5 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-right" })}`}
        >
          <div className="mb-1.5 flex items-center justify-between border-b border-divider pb-1.5">
            <span className="text-caption font-semibold text-ink">{t("issueOutlineTitle")}</span>
            <Button size="sm" variant="ghost" onClick={() => setOpen(false)} className="h-6 px-1.5 text-caption">
              {t("close")}
            </Button>
          </div>
          <ul className="grid max-h-72 gap-0.5 overflow-y-auto">
            {items.map(item => (
              <li key={item.id}>
                <button
                  type="button"
                  onClick={() => {
                    scrollToTarget(item.targetId);
                    setOpen(false);
                  }}
                  className="grid w-full cursor-pointer gap-0.5 rounded-control px-2 py-1.5 text-start text-caption text-ink transition-colors hover:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
                >
                  <span className="truncate font-medium">{item.label}</span>
                  {item.meta && <span className="truncate text-dense tabular-nums text-muted">{item.meta}</span>}
                </button>
              </li>
            ))}
          </ul>
        </nav>
      )}
    </div>
  );
}
