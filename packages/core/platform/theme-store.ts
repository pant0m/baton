import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";
import type { StorageAdapter } from "./storage";

export type ThemePreference = "light" | "dark" | "system";

export const THEME_STORAGE_KEY = "baton.theme";

export interface ThemeState {
  theme: ThemePreference;
  setTheme(theme: ThemePreference): void;
}

export function isThemePreference(value: unknown): value is ThemePreference {
  return value === "light" || value === "dark" || value === "system";
}

/**
 * Inline `<head>` script that applies an explicit light or dark choice before first paint, so the page never flashes
 * the other palette. It reads the layout `createThemeStore` persists (`{ state: { theme } }` under
 * `THEME_STORAGE_KEY`); "system", missing and unreadable values leave the attribute unset for the media query.
 */
export function buildThemeInitScript(): string {
  return `try{var r=localStorage.getItem(${JSON.stringify(THEME_STORAGE_KEY)});var p=r&&JSON.parse(r);`
    + `var t=p&&p.state&&p.state.theme;if(t==="light"||t==="dark")document.documentElement.dataset.theme=t}catch(e){}`;
}

export function createThemeStore(storage: StorageAdapter) {
  return createStore<ThemeState>()(
    persist(
      (set) => ({
        theme: "system",
        setTheme: (theme) => { set({ theme }); },
      }),
      {
        name: THEME_STORAGE_KEY,
        storage: createJSONStorage(() => storage),
        partialize: ({ theme }) => ({ theme }),
        merge: (persisted, current) => {
          const theme = persisted !== null && typeof persisted === "object" && "theme" in persisted
            ? persisted.theme
            : undefined;
          return { ...current, theme: isThemePreference(theme) ? theme : "system" };
        },
      },
    ),
  );
}
