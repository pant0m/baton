"use client";

import { appsQueryOptions, paths, type WorkspaceApp } from "@baton/core";
import { Badge, Button, ConnectorIcon, EmptyState } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { canManageAgents } from "../shared/agent-display";
import { LoadFeedback } from "../shared/load-feedback";
import { TeamShell } from "../shared/team-shell";
import type { AppAction } from "./apps-dialog";
import { catalogDescription } from "./app-catalog-text";
import { allowsScope } from "./app-scope";
import { OAuthReturnNotice } from "./oauth-return-notice";

const AppsDialog = lazy(() => import("./apps-dialog"));

export function AppsPage() {
  useLanguage();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();
  const { search } = useNavigation();
  const target = new URLSearchParams(search).get("app");
  const apps = useQuery(appsQueryOptions(api, workspace.id, me.user.id));
  const [action, setAction] = useState<AppAction>();
  const admin = canManageAgents(workspace.role);
  return <TeamShell activeSection="apps">
    <section className="grid min-w-0 gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("teamApps")}</h1>
        {admin && <Button onClick={() => setAction({ kind: "add" })}>{t("appAdd")}</Button>}
      </header>
      <LoadFeedback queries={[apps]} />
      <OAuthReturnNotice />
      {apps.data?.apps.length === 0 && <EmptyState icon={<ConnectorIcon />} title={t("appEmpty")}
        description={admin ? undefined : t("appEmptyMember")} />}
      <div className="grid gap-3">
        {apps.data?.apps.map(app => <AppCard key={app.id} app={app} admin={admin} slug={workspace.slug}
          catalogText={apps.data.catalog.find(entry => entry.id === app.catalogId)?.description}
          selected={app.id === target} onAction={setAction} />)}
      </div>
      {action && apps.data && <Suspense fallback={null}><AppsDialog key={action.kind} action={action} apps={apps.data}
        onAction={setAction} onClose={() => setAction(undefined)} /></Suspense>}
    </section>
  </TeamShell>;
}

function AppCard({ app, admin, slug, catalogText, selected, onAction }: {
  app: WorkspaceApp; admin: boolean; slug: string; catalogText: string | undefined; selected: boolean; onAction: (action: AppAction) => void;
}) {
  const card = useRef<HTMLElement>(null);
  useEffect(() => { if (selected) card.current?.focus(); }, [selected]);
  const personal = app.allowedAccounts === "both" || app.allowedAccounts === "personal";
  const team = app.allowedAccounts === "both" || app.allowedAccounts === "team";
  const act = (kind: Exclude<AppAction["kind"], "add" | "custom">) => onAction({ kind, appId: app.id });
  const teamExpired = app.oauthStatus === "expired";
  return <article ref={card} tabIndex={-1} aria-label={app.name} className={`grid gap-3 rounded-panel border bg-surface p-4 ${selected ? "border-action" : "border-divider"}`}>
    <div className="flex flex-wrap items-center gap-2"><ConnectorIcon />
      <h2 className="text-heading font-semibold wrap-anywhere">{app.name}</h2>
      {personal && <Badge tone={app.personalNeedsReconnect ? "warning" : app.personalConnected ? "success" : "neutral"}>{t(app.personalNeedsReconnect ? "appPersonalExpired" : app.personalConnected ? "appPersonalConnected" : "appPersonalMissing")}</Badge>}
      {team && <Badge tone={app.oauthStatus === "connected" ? "success" : teamExpired ? "warning" : "neutral"}>
        {t(!app.oauthEnabled ? "appTeamConfig" : app.oauthStatus === "connected" ? "appTeamConnected" : teamExpired ? "appTeamExpired" : "appTeamMissing")}
      </Badge>}
    </div>
    {app.description && <p className="text-control text-muted wrap-anywhere">{app.description === catalogText ? catalogDescription(app.catalogId, app.description) : app.description}</p>}
    {personal && app.personalConnected && <p className="text-control">
      <span className="text-muted">{t("appMachineSetting")}</span> {t(app.allowSharedMachines ? "appSharedMachines" : "appOwnMachines")}
    </p>}
    {app.agents.length > 0 && <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-control">
      <span className="text-muted">{t("appAgents")}</span>
      <ul className="flex flex-wrap gap-x-3 gap-y-1">{app.agents.map(agent => <li key={agent.id} className="inline-flex flex-wrap items-baseline gap-1">
        <NavigationLink href={paths.agent(slug, agent.id)}>{agent.name}</NavigationLink>
        {agent.accountScope !== "unknown" && <span className="text-caption text-muted">
          {t("appAgentAccount", { account: t(agent.accountScope === "personal" ? "appAccountPersonal" : "appAccountTeam") })}</span>}
        {app.allowedAccounts !== "unknown" && agent.accountScope !== "unknown" && !allowsScope(app.allowedAccounts, agent.accountScope) &&
          <span className="text-caption text-warning-ink">{t("appGrantInvalid")}</span>}
      </li>)}</ul>
    </div>}
    <div className="flex flex-wrap items-center gap-2">
      {personal && app.oauthEnabled && <Button size="sm" variant="secondary" onClick={() => act(app.personalConnected ? "machines" : "connect")}>
        {t(app.personalConnected ? "appMachineSetting" : "appConnectPersonal")}</Button>}
      {personal && app.personalNeedsReconnect && <Button size="sm" variant="secondary" onClick={() => act("connect")}>{t("appReconnect")}</Button>}
      {app.personalConnected && <Button size="sm" variant="ghost" onClick={() => act("disconnect")}>{t("appDisconnectPersonal")}</Button>}
      {admin && team && app.oauthEnabled && teamExpired && <Button size="sm" variant="secondary" onClick={() => act("connectTeam")}>{t("appReconnectTeam")}</Button>}
      {admin && team && app.oauthEnabled && <Button size="sm" variant={teamExpired ? "ghost" : "secondary"}
        onClick={() => act(app.oauthStatus === "connected" || teamExpired ? "disconnectTeam" : "connectTeam")}>
        {t(app.oauthStatus === "connected" || teamExpired ? "appDisconnectTeam" : "appConnectTeam")}</Button>}
      {admin && app.oauthEnabled && <Button size="sm" variant="ghost" onClick={() => act("policy")}>{t("appAccountPolicy")}</Button>}
      {admin && <Button size="sm" variant="ghost" className="ms-auto text-danger-ink! hover:bg-danger-surface!" onClick={() => act("remove")}>{t("appRemove")}</Button>}
    </div>
  </article>;
}
