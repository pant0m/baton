import { expect, test } from "vitest";
import { createMemoryStorage, type StorageAdapter } from "../platform/storage";
import {
  agentBuilderStorageKey, clearAgentBuilderSession, readAgentBuilderSession, writeAgentBuilderSession,
  type AgentBuilderSession,
} from "./builder-draft";

const scope = { userId: "alice", workspaceId: "one" };
const session: AgentBuilderSession = {
  runtimeId: "runtime",
  turns: [{ role: "user", text: "Draft a reviewer" }, { role: "assistant", text: "", name: "Reviewer" }],
  draft: {
    name: "Reviewer", description: "Reviews changes", instructions: "Read the diff", model: "auto/flash",
    visibility: "private", conversationStarters: [{ label: "Review", prompt: "Review the open pull request" }],
    suggestedSkillIds: ["skill"],
  },
  skillIds: ["skill", "default-skill"],
  skillDefaultsApplied: true,
  savedAt: "2026-12-05T08:00:00.000Z",
};

test("saves an unfinished builder session per member and workspace", () => {
  const storage = createMemoryStorage();
  expect(readAgentBuilderSession(storage, scope)).toBeNull();
  writeAgentBuilderSession(storage, scope, session);
  expect(readAgentBuilderSession(storage, scope)).toEqual(session);
  expect(readAgentBuilderSession(storage, { ...scope, workspaceId: "two" })).toBeNull();
  expect(readAgentBuilderSession(storage, { ...scope, userId: "bob" })).toBeNull();
  clearAgentBuilderSession(storage, scope);
  expect(readAgentBuilderSession(storage, scope)).toBeNull();
});

test("keeps the latest turns and drops unreadable sessions", () => {
  const storage = createMemoryStorage();
  const turns = Array.from({ length: 60 }, (_, index) => ({ role: "user" as const, text: `turn ${index}` }));
  writeAgentBuilderSession(storage, scope, { ...session, turns });
  expect(readAgentBuilderSession(storage, scope)?.turns.map(turn => turn.text)).toEqual(turns.slice(-50).map(turn => turn.text));

  const key = agentBuilderStorageKey(scope);
  for (const raw of ["{", JSON.stringify({ version: 2, session }), JSON.stringify({ version: 1, session: { ...session, turns: null } })]) {
    storage.setItem(key, raw);
    expect(readAgentBuilderSession(storage, scope)).toBeNull();
  }
  storage.setItem(key, JSON.stringify({ version: 1, session: { ...session, draft: { ...session.draft, visibility: "team" } } }));
  expect(readAgentBuilderSession(storage, scope)?.draft?.visibility).toBe("private");
  storage.setItem(key, JSON.stringify({ version: 1, session: { ...session, draft: { ...session.draft, visibility: undefined } } }));
  expect(readAgentBuilderSession(storage, scope)?.draft?.visibility).toBe("workspace");
});

test("storage failures do not break the builder", () => {
  const broken: StorageAdapter = {
    getItem: () => { throw new Error("blocked"); },
    setItem: () => { throw new Error("full"); },
    removeItem: () => { throw new Error("blocked"); },
  };
  expect(readAgentBuilderSession(broken, scope)).toBeNull();
  expect(() => writeAgentBuilderSession(broken, scope, session)).not.toThrow();
  expect(() => clearAgentBuilderSession(broken, scope)).not.toThrow();
});
