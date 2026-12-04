"use client";

import { paths } from "@baton/core";
import { useEffect } from "react";
import { t, useLanguage } from "../i18n";
import { useLastWorkspace } from "../platform/last-workspace";
import { useNavigation } from "../platform/navigation";
import { useAuth } from "../platform/auth-context";

export function RootRedirect() {
  useLanguage();
  const { me } = useAuth();
  const { replace } = useNavigation();
  const lastWorkspace = useLastWorkspace();

  useEffect(() => {
    const lastSlug = lastWorkspace.getState().slug;
    const workspace = me.workspaces.find(({ slug }) => slug === lastSlug) ?? me.workspaces[0];
    replace(workspace ? paths.workspace(workspace.slug) : paths.onboarding());
  }, [me, lastWorkspace, replace]);

  return <main className="px-6 py-12 text-center text-muted" role="status">{t("loading")}</main>;
}
