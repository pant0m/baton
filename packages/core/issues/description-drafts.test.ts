import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { createIssueDescriptionDraftStore } from "./description-drafts";

test("draft lookup by identifier works with a minimal adapter and is isolated to the reader and workspace", () => {
  const { getItem, setItem, removeItem } = createMemoryStorage();
  const storage = { getItem, setItem, removeItem };
  const drafts = createIssueDescriptionDraftStore(storage, "alice", "first");
  drafts.save("issue-id", { identifier: "REL-7", markdown: "", baseRevision: 3 });
  expect(drafts.find("REL-7")).toEqual(drafts.find("issue-id"));
  expect(drafts.find("rel-7")).toEqual(drafts.find("issue-id"));
  expect(drafts.find("REL-7")).toMatchObject({ markdown: "", baseRevision: 3, updatedAt: expect.any(Number) });
  expect(createIssueDescriptionDraftStore(storage, "bob", "first").find("REL-7")).toBeUndefined();
  expect(createIssueDescriptionDraftStore(storage, "alice", "second").find("issue-id")).toBeUndefined();
  drafts.clear("issue-id");
  expect(drafts.find("REL-7")).toBeUndefined();
});

test("a UUID route is case-insensitive like the issue API", () => {
  const drafts = createIssueDescriptionDraftStore(createMemoryStorage(), "alice", "first");
  const id = "00112233-4455-6677-8899-aabbccddeeff";
  drafts.save(id, { markdown: "local text", baseRevision: 2 });
  expect(drafts.find(id.toUpperCase())).toEqual(drafts.find(id));
});
