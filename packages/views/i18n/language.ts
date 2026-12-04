import type { InterfaceLanguage } from "@baton/core";
import type { MessageKey } from "./catalog/zh";

export const defaultLanguage: InterfaceLanguage = "zh-CN";
let activeLanguage: InterfaceLanguage = defaultLanguage;
let english: Record<MessageKey, string> | undefined;
const listeners = new Set<() => void>();

export const getLanguage = () => activeLanguage;

export function detectLanguage(preferred?: string): InterfaceLanguage {
  return preferred?.toLowerCase().startsWith("en") ? "en" : defaultLanguage;
}

export function subscribeLanguage(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export async function loadLanguage(language: InterfaceLanguage) {
  if (language === "en" && !english) {
    english = (await import("./catalog/en")).english;
  }
}

export async function activateLanguage(language: InterfaceLanguage, signal?: AbortSignal) {
  await loadLanguage(language);
  if (signal?.aborted) return;
  if (typeof document !== "undefined") document.documentElement.lang = language;
  if (activeLanguage === language) return;
  activeLanguage = language;
  for (const listener of listeners) listener();
}

export function englishMessage(key: MessageKey): string | undefined {
  return english?.[key];
}
