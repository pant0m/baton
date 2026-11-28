"use client";

import { agentsQueryOptions, paths, squadsQueryOptions } from "@baton/core";
import { BotIcon, NavTabs, TeamIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { tSquads } from "../i18n/zh-squads";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";

export function WorkforceHeader({ activeTab, actions }: {
  activeTab: "agents" | "squads";
  actions?: ReactNode;
}) {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const agentsQuery = useQuery({ ...agentsQueryOptions(api, workspace.id, { includeArchived: true }), retry: false });
  const squadsQuery = useQuery({ ...squadsQueryOptions(api, workspace.id, { includeArchived: true }), retry: false });

  const activeAgentsCount = agentsQuery.data?.agents.filter(agent => !agent.archivedAt).length;
  const activeSquadsCount = squadsQuery.data?.squads.filter(squad => !squad.archivedAt).length;

  return (
    <header className="grid gap-3.5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h1 className="text-title font-semibold tracking-tight">{t("navWorkforce")}</h1>
          <p className="text-caption text-muted">{t("workforceSubtitle")}</p>
        </div>
        {actions}
      </div>
      <NavTabs
        label={t("workforceNav")}
        onNavigate={push}
        items={[
          {
            key: "agents",
            label: t("agents"),
            href: paths.agents(workspace.slug),
            active: activeTab === "agents",
            count: activeAgentsCount,
            icon: <BotIcon />,
          },
          {
            key: "squads",
            label: tSquads("navSquads"),
            href: paths.squads(workspace.slug),
            active: activeTab === "squads",
            count: activeSquadsCount,
            icon: <TeamIcon />,
          },
        ]}
      />
    </header>
  );
}
