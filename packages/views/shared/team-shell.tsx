"use client";

import {
  agentsQueryOptions, membersQueryOptions, paths, skillsQueryOptions, squadsQueryOptions,
} from "@baton/core";
import {
  ConnectorIcon, BadgeRibbonIcon, BarChartIcon, BotIcon, TeamIcon, TerminalIcon, UserIcon,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useRuntimes } from "./runtime-display";

export type TeamSection = "agents" | "squads" | "members" | "skills" | "apps" | "runtimes" | "usage";

type TeamNavItem = {
  key: TeamSection;
  label: string;
  href: string;
  icon: () => ReactNode;
  count?: number;
  onlineBadge?: number;
};

type TeamNavGroup = {
  key: string;
  title: string;
  items: readonly TeamNavItem[];
};

export function TeamShell({ activeSection, children }: {
  activeSection: TeamSection;
  children: ReactNode;
}) {
  const api = useApi();
  const workspace = useWorkspace();

  const agentsQuery = useQuery({ ...agentsQueryOptions(api, workspace.id, { includeArchived: true }), retry: false });
  const squadsQuery = useQuery({ ...squadsQueryOptions(api, workspace.id, { includeArchived: true }), retry: false });
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), retry: false });
  const skillsQuery = useQuery({ ...skillsQueryOptions(api, workspace.id), retry: false });
  const runtimesQuery = useRuntimes();

  const activeAgentsCount = agentsQuery.data?.agents.filter(agent => !agent.archivedAt).length;
  const activeSquadsCount = squadsQuery.data?.squads.filter(squad => !squad.archivedAt).length;
  const membersCount = membersQuery.data?.members.length;
  const skillsCount = skillsQuery.data?.skills.length;
  const onlineRuntimesCount = runtimesQuery.data?.runtimes.filter(runtime => runtime.online).length;

  const groups: readonly TeamNavGroup[] = [
    {
      key: "agents",
      title: t("teamGroupAgents"),
      items: [
        {
          key: "agents",
          label: t("teamAllAgents"),
          href: paths.agents(workspace.slug),
          icon: BotIcon,
          count: activeAgentsCount,
        },
      ],
    },
    {
      key: "squads-members",
      title: t("teamGroupSquadsAndMembers"),
      items: [
        {
          key: "squads",
          label: t("navSquads"),
          href: paths.squads(workspace.slug),
          icon: TeamIcon,
          count: activeSquadsCount,
        },
        {
          key: "members",
          label: t("teamNavMembers"),
          href: paths.members(workspace.slug),
          icon: UserIcon,
          count: membersCount,
        },
      ],
    },
    {
      key: "resources",
      title: t("teamGroupResources"),
      items: [
        {
          key: "skills",
          label: t("teamNavSkills"),
          href: paths.skills(workspace.slug),
          icon: BadgeRibbonIcon,
          count: skillsCount,
        },
        {
          key: "apps",
          label: t("teamApps"),
          href: paths.apps(workspace.slug),
          icon: ConnectorIcon,
        },
        {
          key: "runtimes",
          label: t("runtimes"),
          href: paths.runtimes(workspace.slug),
          icon: TerminalIcon,
          onlineBadge: onlineRuntimesCount,
        },
        {
          key: "usage",
          label: t("teamNavUsage"),
          href: paths.usage(workspace.slug),
          icon: BarChartIcon,
        },
      ],
    },
  ];

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-5 md:flex-row md:items-start md:gap-7">
      <aside className="w-full shrink-0 md:sticky md:top-6 md:w-52">
        <div className="mb-3 flex items-center justify-between gap-2 px-1 md:px-2.5">
          <span className="text-heading font-semibold tracking-tight text-ink">{t("navWorkforce")}</span>
          <NavigationLink
            href={paths.members(workspace.slug)}
            variant="inline"
            className="text-caption font-medium text-muted! no-underline! hover:text-ink!"
          >
            {t("teamInviteQuick")}
          </NavigationLink>
        </div>
        <nav
          aria-label={t("workforceNav")}
          className="flex items-center gap-2 overflow-x-auto pb-1 md:grid md:gap-4 md:overflow-visible md:pb-0"
        >
          {groups.map(group => (
            <div key={group.key} className="flex shrink-0 items-center gap-1 md:grid md:gap-0.5">
              <p className="hidden px-2.5 pb-1 text-dense font-medium tracking-wider text-muted md:block">
                {group.title}
              </p>
              <ul className="flex items-center gap-1 md:grid md:gap-0.5">
                {group.items.map(({ key, label, href, icon: Glyph, count, onlineBadge }) => {
                  const isActive = activeSection === key;
                  return (
                    <li key={key} className="shrink-0">
                      <NavigationLink
                        href={href}
                        variant="nav"
                        match="section"
                        className={`whitespace-nowrap max-md:rounded-full max-md:border max-md:border-divider max-md:px-3 max-md:py-1 ${
                          isActive ? "bg-surface text-ink shadow-(--shadow-card) ring-1 ring-divider/70" : ""
                        }`}
                      >
                        <span className="flex items-center gap-2">
                          <Glyph />
                          <span className="truncate">{label}</span>
                          {count !== undefined && (
                            <span
                              aria-hidden="true"
                              className="ml-auto shrink-0 text-caption font-normal text-muted tabular-nums"
                            >
                              {count}
                            </span>
                          )}
                          {onlineBadge !== undefined && onlineBadge > 0 && (
                            <span
                              aria-hidden="true"
                              className="ml-auto shrink-0 rounded-full bg-success-surface px-1.5 py-0.5 text-dense leading-none font-medium text-success-ink tabular-nums"
                            >
                              {t("teamRuntimesOnline", { count: onlineBadge })}
                            </span>
                          )}
                        </span>
                      </NavigationLink>
                    </li>
                  );
                })}
              </ul>
            </div>
          ))}
        </nav>
      </aside>
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  );
}
