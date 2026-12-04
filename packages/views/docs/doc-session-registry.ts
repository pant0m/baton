/**
 * Lightweight session purge hooks so deleting an open document clears its
 * in-memory session before unmount without pulling @baton/editor into DocsPage.
 */
const purgeHandlers = new Map<string, () => void>();

export function registerDocSessionPurge(key: string, purge: () => void): () => void {
  purgeHandlers.set(key, purge);
  return () => {
    if (purgeHandlers.get(key) === purge) {
      purgeHandlers.delete(key);
    }
  };
}

export function purgeDocSession(key: string): void {
  purgeHandlers.get(key)?.();
}
