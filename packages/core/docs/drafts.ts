export type StoredDocDraft = { title: string; content: string; revision: number };
const prefix = "baton.doc.drafts/";
const maxCharacters = 4 * 1024 * 1024;

function entries(storage: Storage, scope: string) {
  const names: string[] = [];
  for (let i = 0; i < storage.length; i++) {
    const name = storage.key(i);
    if (name?.startsWith(scope)) names.push(name);
  }
  return names;
}

export function readDocDrafts(storage: Storage, key: string): StoredDocDraft[] {
  return entries(storage, prefix + key + "/").flatMap(name => {
    const raw = storage.getItem(name);
    if (!raw) return [];
    const rows: unknown = JSON.parse(raw);
    if (!Array.isArray(rows) || !rows.every(row => row && typeof row.title === "string" &&
      typeof row.content === "string" && Number.isInteger(row.revision))) throw new Error("Invalid document drafts");
    return rows;
  });
}

function sameDraft(left: StoredDocDraft, right: StoredDocDraft) {
  return left.revision === right.revision && left.content === right.content && left.title === right.title;
}

// Remove only the version the reader saved or explicitly discarded. A second
// tab may have continued typing into its own record in the meantime.
export function removeDocDraft(storage: Storage, key: string, draft: StoredDocDraft) {
  for (const name of entries(storage, prefix + key + "/")) {
    const raw = storage.getItem(name);
    if (!raw) continue;
    const rows: StoredDocDraft[] = JSON.parse(raw);
    const kept = rows.filter(row => !sameDraft(row, draft));
    if (kept.length === rows.length) continue;
    if (kept.length) storage.setItem(name, JSON.stringify(kept));
    else storage.removeItem(name);
  }
}

// Each mounted session owns its record. Reopening a document offers earlier
// records without replacing an unsaved draft from another tab.
export function writeDocDrafts(storage: Storage, key: string, owner: string, drafts: StoredDocDraft[]) {
  const name = prefix + key + "/" + owner;
  if (!drafts.length) {
    storage.removeItem(name);
    return;
  }
  const data = JSON.stringify(drafts);
  let chars = data.length;
  for (const other of entries(storage, prefix)) {
    if (other !== name) chars += storage.getItem(other)?.length ?? 0;
  }
  if (chars > maxCharacters) throw new Error("Document draft storage full");
  storage.setItem(name, data);
}

/** Removes all locally persisted draft records for a deleted document. */
export function clearDocDrafts(storage: Storage, key: string): void {
  for (const name of entries(storage, prefix + key + "/")) {
    storage.removeItem(name);
  }
}
