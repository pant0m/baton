"use client";

import { cachedIssue, issueQueryOptions, paths, statusesQueryOptions, type Agent, type Member } from "@baton/core";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { ComponentProps, ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { Markdown } from "../shared/markdown";
import { StatusIcon } from "../shared/status-icon";
import { statusLabel } from "../shared/status-label";

const issueIdentifier = /^[a-z][a-z0-9]{0,9}-\d+$/iu;
const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/iu;
const relativeOrigin = "https://baton.invalid";

function workspaceIssueReference(href: string, slug: string, apiBase: string) {
  const relative = href.startsWith("/") && !href.startsWith("//");
  const url = relative ? URL.parse(href, relativeOrigin) : URL.parse(href);
  const validOrigin = relative ? url?.origin === relativeOrigin
    : url?.origin === globalThis.location?.origin || url?.origin === URL.parse(apiBase)?.origin;
  if (!url || !validOrigin) return;
  const reference = url.pathname.split("/").at(-1) ?? "";
  if (url.pathname !== paths.issue(slug, reference)) return;
  if (uuid.test(reference)) return reference.toLowerCase();
  if (issueIdentifier.test(reference)) return reference.toUpperCase();
}

function ChatIssueLink({ identifier, label, slug, members, agents, href }: {
  identifier: string;
  label: ReactNode;
  slug: string;
  members: readonly Member[];
  agents?: readonly Agent[];
  href?: string;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const client = useQueryClient();
  const reference = useQuery({ ...issueQueryOptions(api, workspace.id, identifier), retry: false });
  const issue = reference.isError ? undefined : reference.data ?? cachedIssue(client, workspace.id, identifier);
  const statuses = useQuery({ ...statusesQueryOptions(api, workspace.id), enabled: Boolean(issue) });
  const status = statuses.data?.statuses.find(status => status.key === issue?.statusKey);
  const link = href ? URL.parse(href, relativeOrigin) : undefined;
  return (
    <IssueHoverCard identifier={identifier} slug={slug} workspaceId={workspace.id} members={members} agents={agents}
      statuses={statuses.data?.statuses} className="align-baseline">
      <NavigationLink href={paths.issue(slug, issue?.identifier ?? identifier) + (link ? link.search + link.hash : "")}
        className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-control border border-divider bg-surface px-1.5 py-0.5 text-caption leading-tight text-ink! no-underline! hover:border-action/45 focus-visible:outline-2 focus-visible:outline-action"
        title={issue ? `${issue.identifier} ${issue.title} · ${statusLabel(status ?? issue.statusKey)}` : t("mentionIssue")}
        data-mention-kind="issue">
        {issue ? <>
          <StatusIcon statusKey={issue.statusKey} category={status?.category} className="size-3.5 shrink-0" />
          <span className="shrink-0 font-medium text-muted">{issue.identifier}</span>
          <span className="truncate">{issue.title}</span>
        </> : <span className="truncate">{label}</span>}
      </NavigationLink>
    </IssueHoverCard>
  );
}

// Replies are read top to bottom, so blocks get room between them and headings stand out from the text.
// Table cells keep their words whole; a table wider than the column scrolls in its own frame.
const replyBlocks = `[&>*+*]:mt-2.5 [&>*+:is(h3,h4,h5,h6)]:mt-4 [&_li+li]:mt-1 [&_li>:is(ul,ol)]:mt-1
  [&_h3]:text-heading [&_h4]:text-heading [&_td]:wrap-normal [&_th]:wrap-normal`;

export function ChatMarkdown(props: Omit<ComponentProps<typeof Markdown>, "issueLinks" | "className">) {
  const api = useApi();
  const apiBase = api.baseUrl ?? "";
  return <Markdown {...props} apiBase={apiBase} className={replyBlocks} issueLinks={{
    resolveHref: href => workspaceIssueReference(href, props.slug, apiBase),
    render: (identifier, label, href) => <ChatIssueLink identifier={identifier} label={label} href={href}
      slug={props.slug} members={props.members} agents={props.agents} />,
  }} />;
}
