"use client";

import { paths } from "@baton/core";
import { Button, Callout } from "@baton/ui";
import type { ReactNode } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { NavigationLink } from "../platform/navigation";
import { useAuth } from "./auth-guard";
import { useWorkspace } from "./workspace-guard";

export function AppShell({ children }: { children: ReactNode }) {
  const { me, logout } = useAuth();
  const workspace = useWorkspace();

  return (
    <div className="min-h-dvh md:grid md:grid-cols-[14rem_minmax(0,1fr)]">
      <aside className="flex flex-wrap items-center justify-between gap-4 border-b border-divider bg-surface p-5
        md:flex-col md:items-stretch md:border-r md:border-b-0">
        <p className="break-words text-heading font-semibold">{workspace.name}</p>
        <nav className="md:flex-1" aria-label={t("workspaceNav")}>
          <NavigationLink href={paths.settingsTokens(workspace.slug)}>{t("tokens")}</NavigationLink>
        </nav>
        <div className="grid min-w-0 justify-items-start gap-2 md:border-t md:border-divider md:pt-4">
          <p className="max-w-full wrap-break-word text-caption text-muted">{me.user.name}</p>
          {logout.isError && <Callout tone="warning" role="alert">{errorMessage(logout.error)}</Callout>}
          <Button variant="ghost" loading={logout.isPending} onClick={() => logout.mutate()}>{t("logout")}</Button>
        </div>
      </aside>
      <main className="min-w-0 p-5 md:p-10">{children}</main>
    </div>
  );
}
