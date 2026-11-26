"use client";

import { createContext, useContext, type ReactNode, type Ref } from "react";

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

export function NavigationLink({ href, children, title, className = "", ref }: {
  href: string; children: ReactNode; title?: string; className?: string; ref?: Ref<HTMLAnchorElement>;
}) {
  const { pathname, push } = useNavigation();
  return (
    <a ref={ref} href={href} title={title} aria-current={pathname === href ? "page" : undefined}
      className={`rounded-control text-action underline decoration-divider underline-offset-4 hover:decoration-action aria-[current=page]:font-semibold ${className}`}
      onClick={(event) => {
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        push(href);
      }}>
      {children}
    </a>
  );
}
