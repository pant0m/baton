"use client";

import { ApiError, meQueryOptions, paths, useLogoutMutation, type Me } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { createContext, useContext, useEffect, type ReactNode } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useApi } from "./api-context";
import { useNavigation } from "./navigation";
import { RetryCallout } from "../shared/load-feedback";

const AuthContext = createContext<{ me: Me; logout: ReturnType<typeof useLogoutMutation> } | null>(null);

export function useAuth() {
  const auth = useContext(AuthContext);
  if (!auth) throw new Error("AuthGuard is required");
  return auth;
}

export function AuthGuard({ children }: { children: ReactNode }) {
  const api = useApi();
  const me = useQuery(meQueryOptions(api));
  const logout = useLogoutMutation(api);
  const { pathname, search, replace } = useNavigation();
  const unauthorized = me.error instanceof ApiError && me.error.status === 401;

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
      <main className="mx-auto grid max-w-md px-5 py-12">
        <RetryCallout variant="primary" message={errorMessage(me.error)} retrying={me.isFetching}
          onRetry={() => { void me.refetch(); }} />
      </main>
    );
  }
  return <AuthContext.Provider value={{ me: me.data, logout }}>{children}</AuthContext.Provider>;
}
