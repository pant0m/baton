import { createStore } from "zustand/vanilla";
import { persist, type PersistStorage, type StorageValue } from "zustand/middleware";
import type { StorageAdapter } from "./storage";

export interface LastWorkspaceState {
  slug: string | null;
  setSlug(slug: string | null): void;
}

export function createLastWorkspaceStore(storage: StorageAdapter) {
  const persistedStorage: PersistStorage<LastWorkspaceState> = {
    getItem: (name) => {
      const value = storage.getItem(name);
      if (value === null) {
        return null;
      }
      try {
        return JSON.parse(value) as StorageValue<LastWorkspaceState>;
      } catch {
        return null;
      }
    },
    setItem: (name, value) => { storage.setItem(name, JSON.stringify(value)); },
    removeItem: (name) => { storage.removeItem(name); },
  };

  return createStore<LastWorkspaceState>()(
    persist(
      (set) => ({
        slug: null,
        setSlug: (slug) => { set({ slug }); },
      }),
      {
        name: "baton.last-workspace",
        storage: persistedStorage,
      },
    ),
  );
}
