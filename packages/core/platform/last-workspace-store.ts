import { createStore } from "zustand/vanilla";
import { createJSONStorage, persist } from "zustand/middleware";
import { isValidSlug } from "../workspace/slug";
import type { StorageAdapter } from "./storage";

export interface LastWorkspaceState {
  slug: string | null;
  setSlug(slug: string | null): void;
}

export function createLastWorkspaceStore(storage: StorageAdapter) {
  return createStore<LastWorkspaceState>()(
    persist(
      (set) => ({
        slug: null,
        setSlug: (slug) => { set({ slug }); },
      }),
      {
        name: "baton.last-workspace",
        storage: createJSONStorage(() => storage),
        partialize: ({ slug }) => ({ slug }),
        merge: (persisted, current) => {
          const slug = persisted !== null && typeof persisted === "object" && "slug" in persisted
            ? persisted.slug
            : null;
          return {
            ...current,
            slug: typeof slug === "string" && isValidSlug(slug) ? slug : null,
          };
        },
      },
    ),
  );
}
