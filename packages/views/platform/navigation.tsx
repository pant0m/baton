"use client";

import { createContext, useContext, type ReactNode } from "react";

export interface NavigationAdapter {
  push(path: string): void;
  replace(path: string): void;
  pathname: string;
  search: string;
  redirectExternal(url: string): void;
}

const NavigationContext = createContext<NavigationAdapter | null>(null);

export function NavigationProvider({ navigation, children }: {
  navigation: NavigationAdapter;
  children: ReactNode;
}) {
  return <NavigationContext.Provider value={navigation}>{children}</NavigationContext.Provider>;
}

export function useNavigation(): NavigationAdapter {
  const navigation = useContext(NavigationContext);
  if (!navigation) throw new Error("NavigationProvider is required");
  return navigation;
}

export function NavigationLink({ href, children }: { href: string; children: ReactNode }) {
  const { pathname, push } = useNavigation();
  return (
    <a href={href} aria-current={pathname === href ? "page" : undefined}
      className="rounded-control text-action underline decoration-divider underline-offset-4 hover:decoration-action aria-[current=page]:font-semibold"
      onClick={(event) => {
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        push(href);
      }}>
      {children}
    </a>
  );
}
