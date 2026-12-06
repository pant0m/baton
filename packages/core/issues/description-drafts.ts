import { z } from "zod";
import type { StorageAdapter } from "../platform/storage";

const draftSchema = z.object({
  markdown: z.string(),
  baseRevision: z.number().int().nonnegative(),
  identifier: z.string().optional(),
  updatedAt: z.number(),
});
export type IssueDescriptionDraft = z.infer<typeof draftSchema>;

export function createIssueDescriptionDraftStore(storage: StorageAdapter, userId: string, workspaceId: string) {
  const prefix = `baton:issue-description:${userId}:${workspaceId}:`;
  const issueKey = (id: string) => prefix + id.toLowerCase();
  const identifierKey = (identifier: string) => prefix + "identifier:" + identifier.toUpperCase();
  function read(key: string): IssueDescriptionDraft | undefined {
    const value = storage.getItem(key);
    if (!value) return;
    try {
      return draftSchema.safeParse(JSON.parse(value)).data;
    } catch {
      return undefined;
    }
  }
  return {
    find(ref: string) {
      const direct = read(issueKey(ref));
      if (direct) return direct;
      const issueId = storage.getItem(identifierKey(ref));
      if (!issueId) return;
      const draft = read(issueKey(issueId));
      return draft?.identifier?.toUpperCase() === ref.toUpperCase() ? draft : undefined;
    },
    save(issueId: string, draft: Omit<IssueDescriptionDraft, "updatedAt">) {
      const key = issueKey(issueId);
      const oldIdentifier = read(key)?.identifier;
      if (oldIdentifier && oldIdentifier !== draft.identifier) storage.removeItem(identifierKey(oldIdentifier));
      storage.setItem(key, JSON.stringify({ ...draft, updatedAt: Date.now() }));
      if (draft.identifier && storage.getItem(identifierKey(draft.identifier)) !== issueId) {
        storage.setItem(identifierKey(draft.identifier), issueId);
      }
    },
    clear(issueId: string) {
      const key = issueKey(issueId);
      const identifier = read(key)?.identifier;
      storage.removeItem(key);
      if (identifier) storage.removeItem(identifierKey(identifier));
    },
  };
}
