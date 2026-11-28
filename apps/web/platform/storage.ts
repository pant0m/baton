import { createMemoryStorage, type StorageAdapter } from "@baton/core";

function keysWithPrefix(storage: Storage, prefix: string): string[] {
  const keys: string[] = [];
  for (let index = 0; index < storage.length; index++) {
    const key = storage.key(index);
    if (key?.startsWith(prefix)) keys.push(key);
  }
  return keys;
}

export function createBrowserStorage(): StorageAdapter {
  const memory = createMemoryStorage();
  if (typeof window === "undefined") return memory;

  let storage: Storage | null;
  try {
    storage = window.localStorage;
  } catch {
    return memory;
  }

  return {
    keys(prefix) {
      try {
        if (storage) return keysWithPrefix(storage, prefix);
      } catch {
        storage = null;
      }
      return memory.keys?.(prefix) ?? [];
    },
    getItem(key) {
      if (storage) {
        try {
          const value = storage.getItem(key);
          if (value === null) memory.removeItem(key);
          else memory.setItem(key, value);
          return value;
        } catch {
          storage = null;
        }
      }
      return memory.getItem(key);
    },
    setItem(key, value) {
      memory.setItem(key, value);
      try {
        storage?.setItem(key, value);
      } catch {
        storage = null;
      }
    },
    removeItem(key) {
      memory.removeItem(key);
      try {
        storage?.removeItem(key);
      } catch {
        storage = null;
      }
    },
  };
}

export function createDurableBrowserStorage(): StorageAdapter {
  return {
    keys(prefix) {
      if (typeof window === "undefined") return [];
      return keysWithPrefix(window.localStorage, prefix);
    },
    getItem(key) {
      if (typeof window === "undefined") return null;
      try {
        return window.localStorage.getItem(key);
      } catch {
        return null;
      }
    },
    setItem(key, value) {
      if (typeof window === "undefined") {
        throw new Error("Persistent storage is unavailable");
      }
      window.localStorage.setItem(key, value);
    },
    removeItem(key) {
      if (typeof window === "undefined") return;
      try {
        window.localStorage.removeItem(key);
      } catch {
        // Ignore cleanup failures when storage is unavailable.
      }
    },
  };
}
