"use client";

import { NavigationProvider, type NavigationAdapter } from "@baton/views/platform/navigation";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useMemo, type ReactNode } from "react";

export function WebNavigation({ children }: { children: ReactNode }) {
  const { push, replace } = useRouter();
  const pathname = usePathname();
  const params = useSearchParams().toString();
  const adapter = useMemo<NavigationAdapter>(() => ({
    push,
    replace,
    pathname,
    search: params ? `?${params}` : "",
    redirectExternal: (url) => window.location.replace(url),
  }), [push, replace, pathname, params]);

  return <NavigationProvider navigation={adapter}>{children}</NavigationProvider>;
}
