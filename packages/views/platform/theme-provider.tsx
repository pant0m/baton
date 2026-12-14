"use client";

import type { createThemeStore, ThemePreference } from "@baton/core";
import { createContext, useContext, useEffect, useSyncExternalStore, type ReactNode } from "react";

type ThemeStore = ReturnType<typeof createThemeStore>;
export type ResolvedTheme = "light" | "dark";

const ThemeContext = createContext<ThemeStore | null>(null);
const darkSchemeQuery = "(prefers-color-scheme: dark)";

// jsdom and some embedded browsers ship without matchMedia; treat them as light.
function darkSchemeMedia(): MediaQueryList | undefined {
  return typeof window === "undefined" ? undefined : window.matchMedia?.(darkSchemeQuery);
}

function subscribeToScheme(onChange: () => void) {
  const media = darkSchemeMedia();
  media?.addEventListener("change", onChange);
  return () => { media?.removeEventListener("change", onChange); };
}

const prefersDark = () => darkSchemeMedia()?.matches === true;
const serverPrefersDark = () => false;

let switchCleanupFrame = 0;

function applyTheme(theme: ThemePreference, atomic = false) {
  const root = document.documentElement;
  if (atomic) {
    root.dataset.themeSwitching = "";
  }
  // Without the attribute, the stylesheet's prefers-color-scheme rules choose the palette.
  if (theme === "system") delete root.dataset.theme;
  else root.dataset.theme = theme;
  if (atomic && typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
    window.cancelAnimationFrame(switchCleanupFrame);
    switchCleanupFrame = window.requestAnimationFrame(() => {
      switchCleanupFrame = window.requestAnimationFrame(() => {
        delete root.dataset.themeSwitching;
      });
    });
  } else if (atomic) {
    delete root.dataset.themeSwitching;
  }
}

export function ThemeProvider({ store, children }: { store: ThemeStore; children: ReactNode }) {
  // Reads the store directly: the hydration render sees the server snapshot ("system"),
  // and applying that would briefly undo the pre-paint script's explicit choice.
  useEffect(() => {
    applyTheme(store.getState().theme, false);
    const unsubStore = store.subscribe(state => { applyTheme(state.theme, true); });
    const unsubScheme = subscribeToScheme(() => {
      if (store.getState().theme === "system") {
        applyTheme("system", true);
      }
    });
    return () => {
      unsubStore();
      unsubScheme();
    };
  }, [store]);

  return <ThemeContext.Provider value={store}>{children}</ThemeContext.Provider>;
}

export function useTheme(): { theme: ThemePreference; setTheme(theme: ThemePreference): void; resolvedTheme: ResolvedTheme } {
  const store = useContext(ThemeContext);
  if (!store) throw new Error("ThemeProvider is required");
  const { theme, setTheme } = useSyncExternalStore(store.subscribe, store.getState, store.getInitialState);
  const systemDark = useSyncExternalStore(subscribeToScheme, prefersDark, serverPrefersDark);
  const resolvedTheme: ResolvedTheme = theme === "system" ? (systemDark ? "dark" : "light") : theme;
  return { theme, setTheme, resolvedTheme };
}
