"use client";

import { paths } from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useRef, type ReactNode } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { tSquads } from "../i18n/zh-squads";
import { NavigationLink } from "../platform/navigation";
import { useRealtimeDisconnected } from "../platform/realtime";
import { useAuth } from "./auth-guard";
import { Pins } from "./pins";
import { useWorkspace } from "./workspace-guard";

function SquadsIcon() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75"
      strokeLinecap="round" strokeLinejoin="round" className="size-4 shrink-0">
      <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
      <circle cx="9" cy="7" r="4" />
      <path d="M22 21v-2a4 4 0 0 0-3-3.87" />
      <path d="M16 3.13a4 4 0 0 1 0 7.75" />
    </svg>
  );
}

function ChatsIcon() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75"
      strokeLinecap="round" strokeLinejoin="round" className="size-4 shrink-0">
      <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
    </svg>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  const { me, logout } = useAuth();
  const workspace = useWorkspace();
  const disconnected = useRealtimeDisconnected();
  const statusesLink = useRef<HTMLAnchorElement>(null);

  return (
    <div className="min-h-dvh md:grid md:grid-cols-[14rem_minmax(0,1fr)]">
      <aside className="flex flex-wrap items-center justify-between gap-4 border-b border-divider bg-surface p-5
        md:flex-col md:items-stretch md:border-r md:border-b-0">
        <p className="break-words text-heading font-semibold">{workspace.name}</p>
        <nav className="min-w-0 max-w-full md:flex-1" aria-label={t("workspaceNav")}>
          <div className="mb-2"><NavigationLink href={paths.issues(workspace.slug)}>{t("issues")}</NavigationLink></div>
          <div className="mb-2"><NavigationLink href={paths.projects(workspace.slug)}>{t("projects")}</NavigationLink></div>
          <div className="mb-2"><NavigationLink href={paths.agents(workspace.slug)}>{t("agents")}</NavigationLink></div>
          <div className="mb-2">
            <NavigationLink href={paths.squads(workspace.slug)} className="inline-flex items-center gap-1.5">
              <SquadsIcon />
              <span>{tSquads("navSquads")}</span>
            </NavigationLink>
          </div>
          <div className="mb-2">
            <NavigationLink href={paths.chats(workspace.slug)} className="inline-flex items-center gap-1.5">
              <ChatsIcon />
              <span>{tSquads("navChats")}</span>
            </NavigationLink>
          </div>
          <div className="mb-2"><NavigationLink href={paths.skills(workspace.slug)}>{t("skills")}</NavigationLink></div>
          <div className="mb-5"><NavigationLink href={paths.runtimes(workspace.slug)}>{t("runtimes")}</NavigationLink></div>
          <Pins key={workspace.id} followingLink={statusesLink} />
          <h2 className="mb-2 text-caption font-medium text-muted">{t("settings")}</h2>
          <ul className="grid gap-2">
            <li><NavigationLink ref={statusesLink} href={paths.settingsStatuses(workspace.slug)}>{t("statuses")}</NavigationLink></li>
            <li><NavigationLink href={paths.settingsWorkflows(workspace.slug)}>{t("workflows")}</NavigationLink></li>
            <li><NavigationLink href={paths.settingsTokens(workspace.slug)}>{t("tokens")}</NavigationLink></li>
            <li><NavigationLink href={paths.mcpSettings(workspace.slug)}>{t("mcpSettings")}</NavigationLink></li>
          </ul>
        </nav>
        <div className="grid min-w-0 justify-items-start gap-2 md:border-t md:border-divider md:pt-4">
          <p className="max-w-full wrap-break-word text-caption text-muted">{me.user.name}</p>
          {logout.isError && <Callout tone="warning" role="alert">{errorMessage(logout.error)}</Callout>}
          <Button variant="ghost" loading={logout.isPending} onClick={() => logout.mutate()}>{t("logout")}</Button>
        </div>
      </aside>
      <main className="relative min-w-0 p-5 md:p-10">
        <div aria-live="polite" className="pointer-events-none absolute inset-x-5 top-0 z-30 md:inset-x-10">
          {disconnected && <p className="rounded-control bg-warning-surface px-3 py-2 text-caption text-warning-ink">
            {t("realtimeDisconnected")}
          </p>}
        </div>
        {children}
      </main>
    </div>
  );
}
