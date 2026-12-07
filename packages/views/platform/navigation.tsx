"use client";

import { matchesSection } from "@baton/core";
import { buttonClassName, iconButtonClassName } from "@baton/ui";
import { createContext, useContext, type MouseEventHandler, type ReactNode, type Ref } from "react";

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
  inline: "rounded-control text-info-ink underline decoration-info-ink/30 underline-offset-4 transition-colors hover:decoration-info-ink aria-[current=page]:font-semibold",
  title: "rounded-control font-medium text-ink transition-colors hover:text-info-ink aria-[current=page]:font-semibold",
  nav: "block rounded-control px-2.5 py-1.5 text-[13.5px] font-medium text-muted transition-colors hover:bg-surface-subtle/90 hover:text-ink "
    + "aria-[current=page]:bg-surface aria-[current=page]:text-ink aria-[current=page]:shadow-(--shadow-card) aria-[current=page]:ring-1 aria-[current=page]:ring-divider/70",
  button: buttonClassName(),
  icon: iconButtonClassName(),
};

export function NavigationLink({ href, children, title, variant = "inline", match = "exact", matchPaths, className = "", ref, onClick, "data-mention-kind": mentionKind }: {
  href: string; children: ReactNode; title?: string; className?: string; ref?: Ref<HTMLAnchorElement>;
  variant?: keyof typeof linkAppearance; match?: "exact" | "section"; matchPaths?: readonly string[];
  "data-mention-kind"?: string;
  /** Runs before navigation; call `preventDefault()` to keep the link from navigating. */
  onClick?: MouseEventHandler<HTMLAnchorElement>;
}) {
  const { pathname, push } = useNavigation();
  const candidates = matchPaths ?? [href];
  const active = candidates.some(target => match === "section" ? matchesSection(pathname, target) : pathname === target);
  return (
    <a ref={ref} href={href} title={title} data-mention-kind={mentionKind} aria-current={active ? "page" : undefined}
      className={`${linkAppearance[variant]} ${className}`}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        push(href);
      }}>
      {children}
    </a>
  );
}
