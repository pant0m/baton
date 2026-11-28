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
