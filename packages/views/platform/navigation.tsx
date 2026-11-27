"use client";

import { matchesSection } from "@baton/core";
import { buttonClassName } from "@baton/ui";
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

const linkAppearance = {
  inline: "rounded-control text-action underline decoration-divider underline-offset-4 hover:decoration-action aria-[current=page]:font-semibold",
  nav: "block rounded-control px-3 py-2 text-action hover:bg-canvas aria-[current=page]:bg-info-surface aria-[current=page]:font-semibold",
  button: buttonClassName(),
};

export function NavigationLink({ href, children, title, variant = "inline", match = "exact", matchPaths, className = "", ref }: {
  href: string; children: ReactNode; title?: string; className?: string; ref?: Ref<HTMLAnchorElement>;
  variant?: keyof typeof linkAppearance; match?: "exact" | "section"; matchPaths?: readonly string[];
}) {
  const { pathname, push } = useNavigation();
  const candidates = matchPaths ?? [href];
  const active = candidates.some(target => match === "section" ? matchesSection(pathname, target) : pathname === target);
  return (
    <a ref={ref} href={href} title={title} aria-current={active ? "page" : undefined}
      className={`${linkAppearance[variant]} ${className}`}
      onClick={(event) => {
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        push(href);
      }}>
      {children}
    </a>
  );
}
