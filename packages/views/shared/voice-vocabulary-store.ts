import { useCallback, useSyncExternalStore } from "react";

const STORAGE_PREFIX = "baton:voice-vocab:";
const DEFAULT_WORKSPACE_KEY = "default";
const MAX_VOCABULARY_TERMS = 200;

const EMPTY_TERMS: readonly string[] = Object.freeze([]);

type SnapshotCacheEntry = {
  raw: string | null;
  terms: readonly string[];
};

const snapshotCache = new Map<string, SnapshotCacheEntry>();
const listenersByKey = new Map<string, Set<() => void>>();

export function voiceVocabularyStorageKey(workspaceId?: string): string {
  const normalized = workspaceId?.trim() || DEFAULT_WORKSPACE_KEY;
  return `${STORAGE_PREFIX}${normalized}`;
}

function readRawStorage(storageKey: string): string | null {
  if (typeof window === "undefined") return null;
  try {
    return window.localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}

function writeRawStorage(storageKey: string, value: string | null): void {
  if (typeof window === "undefined") return;
  try {
    if (value === null) {
      window.localStorage.removeItem(storageKey);
    } else {
      window.localStorage.setItem(storageKey, value);
    }
  } catch {
    // Ignore storage quota or sandbox errors; keep dictation functional.
  }
}

function normalizeTermList(items: readonly unknown[]): string[] {
  const byLower = new Map<string, string>();
  for (const item of items) {
    if (typeof item !== "string") continue;
    const trimmed = item.trim();
    if (!trimmed) continue;
    const key = trimmed.toLowerCase();
    byLower.set(key, trimmed);
    if (byLower.size >= MAX_VOCABULARY_TERMS) break;
  }
  return [...byLower.values()];
}

function parseRawTerms(raw: string | null): readonly string[] {
  if (!raw) return EMPTY_TERMS;
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return EMPTY_TERMS;
    const normalized = normalizeTermList(parsed);
    return normalized.length === 0 ? EMPTY_TERMS : Object.freeze(normalized);
  } catch {
    return EMPTY_TERMS;
  }
}

function getSnapshotForKey(storageKey: string): readonly string[] {
  const raw = readRawStorage(storageKey);
  const cached = snapshotCache.get(storageKey);
  if (cached && cached.raw === raw) {
    return cached.terms;
  }
  const terms = parseRawTerms(raw);
  snapshotCache.set(storageKey, { raw, terms });
  return terms;
}

function notifyKey(storageKey: string): void {
  const listeners = listenersByKey.get(storageKey);
  if (!listeners) return;
  for (const listener of listeners) {
    listener();
  }
}

function subscribeKey(storageKey: string, listener: () => void): () => void {
  let set = listenersByKey.get(storageKey);
  if (!set) {
    set = new Set();
    listenersByKey.set(storageKey, set);
  }
  set.add(listener);

  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === storageKey) {
      snapshotCache.delete(storageKey);
      listener();
    }
  };
  if (typeof window !== "undefined") {
    window.addEventListener("storage", onStorage);
  }

  return () => {
    set?.delete(listener);
    if (set && set.size === 0) {
      listenersByKey.delete(storageKey);
    }
    if (typeof window !== "undefined") {
      window.removeEventListener("storage", onStorage);
    }
  };
}

export function getWorkspaceVocabulary(workspaceId?: string): string[] {
  return [...getSnapshotForKey(voiceVocabularyStorageKey(workspaceId))];
}

export function setWorkspaceVocabulary(workspaceId: string | undefined, terms: readonly string[]): string[] {
  const storageKey = voiceVocabularyStorageKey(workspaceId);
  const normalized = normalizeTermList(terms);
  const frozen = normalized.length === 0 ? EMPTY_TERMS : Object.freeze([...normalized]);
  const serialized = normalized.length === 0 ? null : JSON.stringify(normalized);
  writeRawStorage(storageKey, serialized);
  snapshotCache.set(storageKey, { raw: readRawStorage(storageKey) ?? serialized, terms: frozen });
  notifyKey(storageKey);
  return normalized;
}

export function addWorkspaceVocabularyTerm(workspaceId: string | undefined, term: string): string[] {
  const trimmed = term.trim();
  if (!trimmed) return getWorkspaceVocabulary(workspaceId);
  const current = getWorkspaceVocabulary(workspaceId);
  const filtered = current.filter(existing => existing.toLowerCase() !== trimmed.toLowerCase());
  return setWorkspaceVocabulary(workspaceId, [...filtered, trimmed]);
}

export function removeWorkspaceVocabularyTerm(workspaceId: string | undefined, term: string): string[] {
  const target = term.trim().toLowerCase();
  if (!target) return getWorkspaceVocabulary(workspaceId);
  const current = getWorkspaceVocabulary(workspaceId);
  return setWorkspaceVocabulary(
    workspaceId,
    current.filter(existing => existing.toLowerCase() !== target),
  );
}

export function useWorkspaceVocabulary(workspaceId?: string) {
  const storageKey = voiceVocabularyStorageKey(workspaceId);
  const subscribe = useCallback((listener: () => void) => subscribeKey(storageKey, listener), [storageKey]);
  const getSnapshot = useCallback(() => getSnapshotForKey(storageKey), [storageKey]);
  const getServerSnapshot = useCallback(() => EMPTY_TERMS, []);

  const terms = useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);

  const addTerm = useCallback((term: string) => {
    addWorkspaceVocabularyTerm(workspaceId, term);
  }, [workspaceId]);

  const removeTerm = useCallback((term: string) => {
    removeWorkspaceVocabularyTerm(workspaceId, term);
  }, [workspaceId]);

  return { terms, addTerm, removeTerm };
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/gu, "\\$&");
}

function splitTermParts(term: string): string[] {
  const byDelimiters = term.split(/[\s_-]+/u).filter(Boolean);
  const parts: string[] = [];
  for (const segment of byDelimiters) {
    const camelPieces = segment
      .replace(/([a-z0-9])([A-Z])/gu, "$1\0$2")
      .replace(/([A-Z]+)([A-Z][a-z])/gu, "$1\0$2")
      .split("\0")
      .filter(Boolean);
    parts.push(...camelPieces);
  }
  return parts;
}

/**
 * Purely local vocabulary normalization against workspace-specific terms
 * (custom terms, agent names, project names). Never transmits data externally.
 */
export function applyVocabularyCorrections(transcript: string, terms: readonly string[]): string {
  if (!transcript || terms.length === 0) return transcript;

  const uniqueTerms: string[] = [];
  const seenLower = new Set<string>();
  for (const raw of terms) {
    const trimmed = raw.trim();
    if (!trimmed) continue;
    const lower = trimmed.toLowerCase();
    if (seenLower.has(lower)) continue;
    seenLower.add(lower);
    uniqueTerms.push(trimmed);
  }
  if (uniqueTerms.length === 0) return transcript;

  // Prefer longer phrases before shorter sub-terms.
  uniqueTerms.sort((left, right) => right.length - left.length);

  let result = transcript;

  for (const canonical of uniqueTerms) {
    const prefixBoundary = /^[A-Za-z0-9]/u.test(canonical) ? "(?<![A-Za-z0-9])" : "";
    const suffixBoundary = /[A-Za-z0-9]$/u.test(canonical) ? "(?![A-Za-z0-9])" : "";

    const parts = splitTermParts(canonical);
    if (parts.length >= 2) {
      const multiPartPattern = new RegExp(
        `${prefixBoundary}${parts.map(escapeRegExp).join("[\\s_-]*")}${suffixBoundary}`,
        "giu",
      );
      result = result.replace(multiPartPattern, canonical);
      continue;
    }

    if (/^[A-Za-z]{5,24}$/u.test(canonical)) {
      const splitBranches: string[] = [escapeRegExp(canonical)];
      for (let idx = 2; idx <= canonical.length - 2; idx += 1) {
        const left = escapeRegExp(canonical.slice(0, idx));
        const right = escapeRegExp(canonical.slice(idx));
        splitBranches.push(`${left}[\\s-]+${right}`);
      }
      const compoundPattern = new RegExp(
        `${prefixBoundary}(?:${splitBranches.join("|")})${suffixBoundary}`,
        "giu",
      );
      result = result.replace(compoundPattern, canonical);
      continue;
    }

    const exactPattern = new RegExp(
      `${prefixBoundary}${escapeRegExp(canonical)}${suffixBoundary}`,
      "giu",
    );
    result = result.replace(exactPattern, canonical);
  }

  return result;
}
