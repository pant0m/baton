import { expect, test } from "vitest";
import { ACTOR_KINDS, actorKeyOf, decodeActorKey, encodeActorKey, isActorKeyOfKind } from "./index";

test("encodeActorKey joins the kind and ID", () => {
  expect(encodeActorKey("member", "user-1")).toBe("member:user-1");
  expect(encodeActorKey("agent", "a")).toBe("agent:a");
  expect(encodeActorKey("squad", "s")).toBe("squad:s");
});

test("actorKeyOf maps missing actors and IDs to the empty option", () => {
  expect(actorKeyOf(null)).toBe("");
  expect(actorKeyOf(undefined)).toBe("");
  expect(actorKeyOf({ type: "agent", id: null })).toBe("");
  expect(actorKeyOf({ type: "agent", id: "" })).toBe("");
  expect(actorKeyOf({ type: "squad", id: "s" })).toBe("squad:s");
});

test("decodeActorKey round-trips every kind", () => {
  for (const kind of ACTOR_KINDS) {
    expect(decodeActorKey(encodeActorKey(kind, "id"))).toEqual({ type: kind, id: "id" });
  }
  expect(decodeActorKey("agent:a:b")).toEqual({ type: "agent", id: "a:b" });
});

test("decodeActorKey rejects malformed, empty, and unknown keys", () => {
  for (const value of ["", "none", "member", "member:", ":id", "unknown:id", "robot:id"]) {
    expect(decodeActorKey(value)).toBeNull();
  }
});

test("decodeActorKey limits the accepted kinds", () => {
  expect(decodeActorKey("squad:s", ["agent", "member"])).toBeNull();
  expect(decodeActorKey("member:m", ["agent", "member"])).toEqual({ type: "member", id: "m" });
});

test("isActorKeyOfKind checks the kind of a filter value", () => {
  expect(isActorKeyOfKind("squad:s", "squad")).toBe(true);
  expect(isActorKeyOfKind("agent:s", "squad")).toBe(false);
  expect(isActorKeyOfKind(undefined, "squad")).toBe(false);
  expect(isActorKeyOfKind("none", "squad")).toBe(false);
});
