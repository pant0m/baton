import { paths } from "@baton/core";
import { useLastWorkspace } from "@baton/views/platform/last-workspace";
import { NavigationProvider, type NavigationAdapter } from "@baton/views/platform/navigation";
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";

const TOP_LEVEL_ROUTES = new Set(["login", "cli-auth", "onboarding"]);

interface LocationSnapshot {
  pathname: string;
  search: string;
}

function readBrowserLocation(): LocationSnapshot {
  if (typeof window === "undefined") {
    return { pathname: "/", search: "" };
  }
  return {
    pathname: window.location.pathname || "/",
    search: window.location.search || "",
  };
}

function resolveWorkspaceSlugFromPath(pathname: string): string | null {
  const [first] = pathname.replace(/^\/+/u, "").split("/");
  if (!first || TOP_LEVEL_ROUTES.has(first)) return null;
  try {
    return decodeURIComponent(first);
  } catch {
    return first;
  }
}

function extractNavigateTarget(event: Event): string | null {
  if (!(event instanceof CustomEvent)) return null;
  const detail: unknown = event.detail;
  if (typeof detail === "string" && detail.length > 0) return detail;
  if (typeof detail === "object" && detail !== null && "path" in detail) {
    const pathValue: unknown = Reflect.get(detail, "path");
    if (typeof pathValue === "string" && pathValue.length > 0) return pathValue;
  }
  return null;
}

export function DesktopNavigation({ children }: { children: ReactNode }) {
  const [location, setLocation] = useState<LocationSnapshot>(readBrowserLocation);
  const lastWorkspace = useLastWorkspace();

  const applyHistoryChange = useCallback((target: string, mode: "push" | "replace") => {
    if (typeof window === "undefined") return;
    const resolved = new URL(target, window.location.origin);
    const nextHref = `${resolved.pathname}${resolved.search}${resolved.hash}`;
    if (mode === "push") {
      window.history.pushState(null, "", nextHref);
    } else {
      window.history.replaceState(null, "", nextHref);
    }
    setLocation({ pathname: resolved.pathname, search: resolved.search });
  }, []);

  const push = useCallback((target: string) => {
    applyHistoryChange(target, "push");
  }, [applyHistoryChange]);

  const replace = useCallback((target: string) => {
    applyHistoryChange(target, "replace");
  }, [applyHistoryChange]);

  useEffect(() => {
    const onPopState = () => {
      setLocation(readBrowserLocation());
    };
    const onDesktopNavigate = (event: Event) => {
      const target = extractNavigateTarget(event);
      if (!target) return;
      if (target === ":settings" || target === "settings") {
        const slug =
          resolveWorkspaceSlugFromPath(window.location.pathname) ??
          lastWorkspace.getState().slug;
        applyHistoryChange(slug ? paths.settingsDesktop(slug) : paths.login(), "push");
        return;
      }
      applyHistoryChange(target, "push");
    };

    window.addEventListener("popstate", onPopState);
    window.addEventListener("baton:navigate", onDesktopNavigate);
    return () => {
      window.removeEventListener("popstate", onPopState);
      window.removeEventListener("baton:navigate", onDesktopNavigate);
    };
  }, [applyHistoryChange, lastWorkspace]);

  const adapter = useMemo<NavigationAdapter>(() => ({
    push,
    replace,
    pathname: location.pathname,
    search: location.search,
    redirectExternal: (url: string) => {
      window.location.assign(url);
    },
  }), [push, replace, location.pathname, location.search]);

  return <NavigationProvider navigation={adapter}>{children}</NavigationProvider>;
}
