"use client";

import { ApiError, meQueryOptions, paths, useLogoutMutation } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { AuthContext } from "../platform/auth-context";
import { useDesktopBridge } from "../platform/desktop-bridge";
import { useNavigation } from "../platform/navigation";
import { DesktopServerSwitcher } from "./desktop-server-switcher";
import { errorMessage } from "./error-message";
import { purgeLive } from "./live-tickets";
import { RetryCallout } from "./load-feedback";

export function AuthGuard({ children }: { children: ReactNode }) {
  useLanguage();
  const api = useApi();
  const bridge = useDesktopBridge();
  const me = useQuery(meQueryOptions(api));
  const logout = useLogoutMutation(api);
  const { pathname, search, replace } = useNavigation();
  const unauthorized = me.error instanceof ApiError && me.error.status === 401;

  useEffect(() => {
    if (logout.isSuccess || unauthorized) purgeLive();
  }, [logout.isSuccess, unauthorized]);
  useEffect(() => {
    if (logout.isSuccess) {
      replace(paths.login());
    } else if (!logout.isPending && unauthorized) {
      replace(`${paths.login()}?next=${encodeURIComponent(pathname + search)}`);
    }
  }, [logout.isSuccess, logout.isPending, unauthorized, pathname, search, replace]);

  if (me.isPending || unauthorized || logout.isSuccess) {
    return <main className="px-6 py-12 text-center text-muted" role="status">{t("loading")}</main>;
  }
  if (me.data === undefined) {
    return (
      <main className="mx-auto grid max-w-md gap-4 px-5 py-12">
        <RetryCallout variant="primary" message={errorMessage(me.error)} retrying={me.isFetching}
          onRetry={() => { void me.refetch(); }} />
        {bridge && (
          <DesktopServerSwitcher
            bridge={bridge}
            defaultExpanded
            onSaved={() => { void me.refetch(); }}
          />
        )}
      </main>
    );
  }
  return <AuthContext.Provider value={{ me: me.data, logout }}>{children}</AuthContext.Provider>;
}
