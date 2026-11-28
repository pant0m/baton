import type { Member } from "@baton/core";
import { expect, test } from "vitest";
import { findById, findMember, indexBy } from "./actor-directory";

const member = (userId: string, name: string) => ({ userId, name }) as Member;

test("finds entities by id and members by user id", () => {
  const agents = [{ id: "a1", name: "Coder" }, { id: "a2", name: "Reviewer" }];
  expect(findById(agents, "a2")?.name).toBe("Reviewer");
  expect(findById(agents, "missing")).toBeUndefined();
  expect(findById(agents, null)).toBeUndefined();
  expect(findById(undefined, "a1")).toBeUndefined();
  expect(findMember([member("u1", "Alice")], "u1")?.name).toBe("Alice");
  expect(findMember([member("u1", "Alice")], undefined)).toBeUndefined();
});

test("keeps the first item for duplicate keys like Array.find", () => {
  const items = [{ id: "x", name: "first" }, { id: "x", name: "second" }];
  expect(findById(items, "x")?.name).toBe("first");
});

test("reuses the index for the same list and rebuilds it for a new one", () => {
  const keyOf = (item: { id: string }) => item.id;
  const items = [{ id: "a" }];
  expect(indexBy(items, keyOf)).toBe(indexBy(items, keyOf));
  expect(indexBy([...items], keyOf)).not.toBe(indexBy(items, keyOf));
});
