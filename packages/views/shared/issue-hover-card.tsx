"use client";

import {
  agentsQueryOptions,
  issueQueryOptions,
  membersQueryOptions,
  paths,
  statusesQueryOptions,
  type Actor,
  type Agent,
  type Issue,
  type Member,
  type Status,
} from "@baton/core";
import { Avatar, Badge, type BadgeTone } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { t, type MessageKey } from "../i18n";
import { useOptionalApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { findById, findMember } from "./actor-directory";
import { agentName } from "./actor-options";
import { statusLabel } from "./status-label";

const hoverPriorityTones: Record<Issue["priority"], BadgeTone> = {
  urgent: "danger",
  high: "warning",
  medium: "info",
  low: "neutral",
  none: "neutral",
  unknown: "neutral",
};

const hoverPriorityLabels: Record<Issue["priority"], MessageKey> = {
  urgent: "issuePriorityUrgent",
  high: "issuePriorityHigh",
  medium: "issuePriorityMedium",
  low: "issuePriorityLow",
  none: "issuePriorityNone",
  unknown: "issueUnknownPriority",
};

function resolveMemberLabel(id: string, members: readonly Member[] | undefined, truncated = false): string {
  if (!members) return t("issueMemberUnavailable");
  return findMember(members, id)?.name ?? t(truncated ? "issueMemberUnavailable" : "issueFormerMember");
}

function resolveActorLabel(
  actor: Actor | null,
  members: readonly Member[] | undefined,
  truncated = false,
  agents?: readonly Agent[],
): string {
  if (!actor) return t("issueUnassigned");
  if (actor.type === "member") return resolveMemberLabel(actor.id, members, truncated);
  if (actor.type === "agent") return agentName(actor.id, agents);
  if (actor.type === "squad") return t("issueSquadAssignee");
  return t("issueUnknownAssignee");
}

export interface IssueHoverCardProps {
  identifier: string;
  slug?: string;
  workspaceId?: string;
  members?: readonly Member[];
  agents?: readonly Agent[];
  statuses?: readonly Status[];
  disabled?: boolean;
  delayMs?: number;
  className?: string;
  children: ReactNode;
}

function normalizeIdentifier(raw: string): string {
  return raw.replace(/^#+/u, "").trim();
}

function IssueHoverCardBody({
  api,
  identifier,
  slug,
  workspaceId,
  members: membersProp,
  agents: agentsProp,
  statuses: statusesProp,
}: {
  api: NonNullable<ReturnType<typeof useOptionalApi>>;
  identifier: string;
  slug?: string;
  workspaceId?: string;
  members?: readonly Member[];
  agents?: readonly Agent[];
  statuses?: readonly Status[];
}) {
  const supported = typeof (api as { getIssue?: unknown }).getIssue === "function";
  const wsId = workspaceId ?? (typeof api.getWorkspaceId === "function" ? api.getWorkspaceId() ?? "" : "");

  const issueQuery = useQuery({
    ...issueQueryOptions(api, wsId, identifier),
    enabled: Boolean(wsId && identifier && supported),
  });
  const statusesQuery = useQuery({
    ...statusesQueryOptions(api, wsId),
    enabled: Boolean(wsId && !statusesProp && typeof (api as { listStatuses?: unknown }).listStatuses === "function"),
  });
  const membersQuery = useQuery({
    ...membersQueryOptions(api, wsId),
    enabled: Boolean(wsId && !membersProp && typeof (api as { listMembers?: unknown }).listMembers === "function"),
  });
  const agentsQuery = useQuery({
    ...agentsQueryOptions(api, wsId),
    enabled: Boolean(wsId && !agentsProp && typeof (api as { listAgents?: unknown }).listAgents === "function"),
  });

  const issue = issueQuery.data;
  const statuses = statusesProp ?? statusesQuery.data?.statuses ?? [];
  const members = membersProp ?? membersQuery.data?.members;
  const agents = agentsProp ?? agentsQuery.data?.agents;

  if (issueQuery.isPending) {
    return (
      <div
        role="tooltip"
        aria-label={t("issueHoverPreviewLabel", { identifier })}
        data-issue-hover-card={identifier}
        className="absolute start-0 bottom-full z-50 mb-1.5 w-72 rounded-panel border border-divider bg-surface p-3 text-caption text-muted shadow-(--shadow-popover)"
      >
        {t("loading")}
      </div>
    );
  }

  if (!issue) return null;

  const statusText = statusLabel(statuses.find(item => item.key === issue.statusKey) ?? issue.statusKey);
  const assignee = issue.assignee;
  const assigneeText = resolveActorLabel(assignee, members, membersQuery.data?.truncated, agents);
  const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
  const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
  const ownerText = issue.ownerId
    ? resolveMemberLabel(issue.ownerId, members, membersQuery.data?.truncated)
    : t("issueOwnerUnset");

  return (
    <div
      role="tooltip"
      aria-label={t("issueHoverPreviewLabel", { identifier: issue.identifier })}
      data-issue-hover-card={issue.identifier}
      className="absolute start-0 bottom-full z-50 mb-1.5 grid w-80 max-w-[calc(100vw-2rem)] gap-2 rounded-panel border border-divider bg-surface p-3.5 text-caption text-ink shadow-(--shadow-popover)"
    >
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <span className="font-mono text-dense font-semibold tabular-nums text-muted">{issue.identifier}</span>
        <div className="flex flex-wrap items-center gap-1">
          <Badge tone="neutral">{statusText}</Badge>
          <Badge tone={hoverPriorityTones[issue.priority]}>{t(hoverPriorityLabels[issue.priority])}</Badge>
        </div>
      </div>

      {slug ? (
        <NavigationLink
          variant="title"
          href={paths.issue(slug, issue.identifier)}
          className="text-control font-semibold text-ink wrap-anywhere"
        >
          {issue.title}
        </NavigationLink>
      ) : (
        <p className="text-control font-semibold text-ink wrap-anywhere">{issue.title}</p>
      )}

      <dl className="grid grid-cols-[auto_1fr] items-center gap-x-2.5 gap-y-1 border-t border-divider/70 pt-2 text-caption">
        <dt className="text-muted">{t("issueAssignee")}</dt>
        <dd className="flex min-w-0 items-center gap-1.5 text-ink">
          {assignee && assigneeText !== t("issueMemberUnavailable") && (
            <Avatar
              name={assigneeText}
              size="xs"
              kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
              avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
              seed={assignee.id}
              isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
            />
          )}
          <span className="truncate">{assigneeText}</span>
        </dd>

        <dt className="text-muted">{t("issueOwnerLabel")}</dt>
        <dd className="truncate text-ink">{ownerText}</dd>

        {(issue.dueDate || issue.startDate) && (
          <>
            <dt className="text-muted">{t("issueDueDate")}</dt>
            <dd className="font-mono text-dense tabular-nums text-ink">
              {issue.startDate && issue.dueDate
                ? `${issue.startDate} → ${issue.dueDate}`
                : (issue.dueDate ?? issue.startDate)}
            </dd>
          </>
        )}
      </dl>
    </div>
  );
}

export function IssueHoverCard({
  identifier,
  slug,
  workspaceId,
  members,
  agents,
  statuses,
  disabled = false,
  delayMs = 220,
  className,
  children,
}: IssueHoverCardProps) {
  const api = useOptionalApi();
  const normalized = normalizeIdentifier(identifier);
  const [open, setOpen] = useState(false);
  const openTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const closeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  function clearTimers() {
    if (openTimerRef.current !== null) {
      clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
    if (closeTimerRef.current !== null) {
      clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }

  useEffect(() => clearTimers, []);

  if (disabled || !normalized || !api) {
    return <>{children}</>;
  }

  function scheduleOpen() {
    if (closeTimerRef.current !== null) {
      clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
    if (open || openTimerRef.current !== null) return;
    openTimerRef.current = setTimeout(() => {
      openTimerRef.current = null;
      setOpen(true);
    }, delayMs);
  }

  function scheduleClose() {
    if (openTimerRef.current !== null) {
      clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
    if (closeTimerRef.current !== null) clearTimeout(closeTimerRef.current);
    closeTimerRef.current = setTimeout(() => {
      closeTimerRef.current = null;
      setOpen(false);
    }, 140);
  }

  return (
    <span
      className={`relative inline-flex min-w-0 max-w-full items-center ${className ?? ""}`}
      onMouseEnter={scheduleOpen}
      onMouseLeave={scheduleClose}
      onFocus={scheduleOpen}
      onBlur={scheduleClose}
      onKeyDown={event => {
        if (event.key === "Escape" && open) {
          event.stopPropagation();
          clearTimers();
          setOpen(false);
        }
      }}
    >
      {children}
      {open && (
        <IssueHoverCardBody
          api={api}
          identifier={normalized}
          slug={slug}
          workspaceId={workspaceId}
          members={members}
          agents={agents}
          statuses={statuses}
        />
      )}
    </span>
  );
}
