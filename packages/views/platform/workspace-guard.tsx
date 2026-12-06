"use client";

import { clearWorkspaceCache, isWorkspaceGuest, matchesSection, paths, setCurrentWorkspace, watchWorkspaceAccess, type Workspace } from "@baton/core";
import { Callout } from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { t, useLanguage } from "../i18n";
import { useLastWorkspace } from "./last-workspace";
import { NavigationLink, useNavigation } from "./navigation";
import { useAuth } from "./auth-context";

const guestRestrictedPages = [
  paths.agents, paths.squads, paths.members, paths.usage, paths.dashboard, paths.runtimes, paths.chats, paths.skills, paths.apps,
  paths.settingsMembers, paths.settingsAutopilots, paths.extensions,
];

const WorkspaceContext = createContext<Workspace | null>(null);

export function useWorkspace(): Workspace {
  const workspace = useContext(WorkspaceContext);
  if (!workspace) throw new Error("WorkspaceGuard is required");
  return workspace;
}

/** Whether the signed-in member is a guest of this workspace: they see only their projects and never work with agents. */
export function useIsGuest(): boolean {
  return isWorkspaceGuest(useWorkspace().role);
}

export function WorkspaceGuard({ slug, children }: { slug: string; children: ReactNode }) {
  useLanguage();
  const { me } = useAuth();
  const workspace = me.workspaces.find((item) => item.slug === slug);
  const workspaceId = workspace?.id;
  const lastWorkspace = useLastWorkspace();
  const { pathname, replace } = useNavigation();
  const client = useQueryClient();
  const [scope, setScope] = useState<{ id: string; slug: string }>();

  useEffect(() => {
    if (!workspaceId) return;
    setCurrentWorkspace(slug, workspaceId);
    lastWorkspace.getState().setSlug(slug);
    setScope({ id: workspaceId, slug });
    return () => setCurrentWorkspace(null, null);
  }, [slug, workspaceId, lastWorkspace]);

  const departed = !workspace && (scope?.slug === slug || lastWorkspace.getState().slug === slug);
  const nextWorkspace = me.workspaces[0];
  const restricted = workspace?.role === "guest" && guestRestrictedPages.some(page => matchesSection(pathname, page(slug)));
  useEffect(() => {
    if (departed) {
      if (scope?.slug === slug) clearWorkspaceCache(client, scope.id);
      lastWorkspace.getState().setSlug(nextWorkspace?.slug ?? null);
      replace(nextWorkspace ? paths.workspace(nextWorkspace.slug) : paths.onboarding());
    } else if (restricted) {
      replace(paths.issues(slug));
    }
  }, [client, departed, lastWorkspace, nextWorkspace, replace, restricted, scope, slug]);

  useEffect(() => workspaceId ? watchWorkspaceAccess(client, workspaceId) : undefined, [client, workspaceId]);

  if (departed || restricted) return null;
  if (!workspace) {
    return (
      <main className="mx-auto grid max-w-md justify-items-start gap-4 px-5 py-12">
        <Callout tone="warning" role="alert">{t("workspaceNotFound")}</Callout>
        <NavigationLink href="/">{t("backHome")}</NavigationLink>
      </main>
    );
  }
  if (scope?.id !== workspaceId || scope?.slug !== slug) return null;
  return <WorkspaceContext.Provider value={workspace}>{children}</WorkspaceContext.Provider>;
}
