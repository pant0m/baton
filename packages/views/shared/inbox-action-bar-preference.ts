import { useSyncExternalStore } from "react";
import { localBrowserStorage } from "../platform/local-storage";

// Stays on this device: the bar is a layout choice, and its shortcuts keep working without it.
const storageKey = "baton:inbox-action-bar";
const listeners = new Set<() => void>();

export function inboxActionBarHidden() {
  return localBrowserStorage.getItem(storageKey) === "hidden";
}

export function setInboxActionBarHidden(hidden: boolean) {
  if (hidden) localBrowserStorage.setItem(storageKey, "hidden");
  else localBrowserStorage.removeItem(storageKey);
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  const onStorage = (event: StorageEvent) => {
    if (event.key === storageKey) listener();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", onStorage);
  };
}

export function useInboxActionBarHidden() {
  return useSyncExternalStore(subscribe, inboxActionBarHidden, () => false);
}
