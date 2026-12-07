"use client";

import { ApiError, meQueryOptions, paths, useDeleteAccountMutation, useLogoutMutation } from "@baton/core";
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
import { providerSignOutUrl } from "./provider-sign-out";

export function AuthGuard({ children }: { children: ReactNode }) {
  useLanguage();
  const api = useApi();
  const bridge = useDesktopBridge();
  const me = useQuery(meQueryOptions(api));
  const logout = useLogoutMutation(api);
  const deleteAccount = useDeleteAccountMutation(api);
  const { pathname, search, replace, redirectExternal } = useNavigation();
  const unauthorized = me.error instanceof ApiError && me.error.status === 401;
  const signedOut = logout.isSuccess || deleteAccount.isSuccess;
  const signingOut = logout.isPending || deleteAccount.isPending;
  const endSessionUrl = providerSignOutUrl(logout.data, bridge);

  useEffect(() => {
    if (signedOut || unauthorized) purgeLive();
  }, [signedOut, unauthorized]);
  useEffect(() => {
    if (signedOut) {
      if (endSessionUrl) redirectExternal(endSessionUrl);
      else replace(paths.login());
    } else if (!signingOut && unauthorized) {
      replace(`${paths.login()}?next=${encodeURIComponent(pathname + search)}`);
    }
  }, [signedOut, signingOut, unauthorized, pathname, search, replace, redirectExternal, endSessionUrl]);

  if (me.isPending || unauthorized || signedOut) {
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
  return <AuthContext.Provider value={{ me: me.data, logout, deleteAccount }}>{children}</AuthContext.Provider>;
}
