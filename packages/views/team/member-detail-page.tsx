"use client";

import { memberOverviewQueryOptions, paths } from "@baton/core";
import { Avatar } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { formatDateTimeShort, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { AgentWorkloadBadge } from "../shared/agent-workload-badge";
import { LoadFeedback } from "../shared/load-feedback";
import { RoleBadge } from "../shared/workspace-role";
import { TeamShell } from "../shared/team-shell";

export function MemberDetailPage({ userId }: { userId: string }) {
  useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const { replace } = useNavigation();
  const guest = workspace.role === "guest";
  const overview = useQuery({ ...memberOverviewQueryOptions(api, workspace.id, userId), enabled: !guest });
  useEffect(() => {
    if (guest) replace(paths.projects(workspace.slug));
  }, [guest, replace, workspace.slug]);
  if (guest) return null;
  const data = overview.data;
  return <TeamShell activeSection="members">
    <section className="grid gap-5">
      <NavigationLink variant="title" className="justify-self-start text-caption" href={paths.members(workspace.slug)}>
        {t("settingsNavMembers")}
      </NavigationLink>
      <LoadFeedback queries={[overview]} />
      {data && !overview.isError && <>
        <header className="flex flex-wrap items-center gap-3">
          <Avatar kind="member" size="lg" name={data.member.name} seed={userId} avatar={data.member.avatar} />
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-title font-semibold wrap-anywhere">{data.member.name}</h1>
              <RoleBadge role={data.member.role} />
            </div>
            <p className="text-control text-muted wrap-anywhere">{data.member.email}</p>
            {data.member.createdAt && <p className="text-caption text-muted">
              {t("memberColumnJoined")} <time className="tabular-nums" dateTime={data.member.createdAt}>{formatDateTimeShort(data.member.createdAt)}</time>
            </p>}
          </div>
        </header>
        <section className="grid gap-2">
          <h2 className="text-heading font-semibold">{t("memberOverviewIssues")}</h2>
          {data.issues.length ? <ul className="divide-y divide-divider">
            {data.issues.map(issue => <li key={issue.id}>
              <NavigationLink variant="title" href={paths.issue(workspace.slug, issue.identifier)} className="flex items-baseline gap-3 py-2">
                <span className="shrink-0 font-mono text-caption text-muted">{issue.identifier}</span>
                <span className="min-w-0 wrap-anywhere">{issue.title}</span>
              </NavigationLink>
            </li>)}
          </ul> : <p className="text-control text-muted">{t("memberOverviewNoIssues")}</p>}
        </section>
        <section className="grid gap-2">
          <h2 className="text-heading font-semibold">{t("memberOverviewAgents")}</h2>
          {data.agents.length ? <ul className="divide-y divide-divider">
            {data.agents.map(agent => <li key={agent.id} className="flex flex-wrap items-center gap-2 py-2">
              <Avatar kind="agent" size="xs" name={agent.name} seed={agent.id} avatar={agent.avatar} />
              <NavigationLink variant="title" href={paths.agent(workspace.slug, agent.id)}>{agent.name}</NavigationLink>
              <AgentWorkloadBadge online={agent.online} activeRunCount={agent.activeRunCount} />
            </li>)}
          </ul> : <p className="text-control text-muted">{t("memberOverviewNoAgents")}</p>}
        </section>
      </>}
    </section>
  </TeamShell>;
}
