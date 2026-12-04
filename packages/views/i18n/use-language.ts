"use client";

import { useSyncExternalStore } from "react";
import { defaultLanguage, getLanguage, subscribeLanguage } from "./language";

export function useLanguage() {
  return useSyncExternalStore(subscribeLanguage, getLanguage, () => defaultLanguage);
}
