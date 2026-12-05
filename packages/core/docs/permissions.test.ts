import { describe, expect, it } from "vitest";
import { canDeleteDocResource } from "./permissions";

describe("canDeleteDocResource", () => {
  const agents = [
    { id: "agent-alice", createdBy: "user-alice" },
    { id: "agent-bob", createdBy: "user-bob" },
  ];

  it("allows workspace owners and admins to delete any doc or folder", () => {
    const otherMemberItem = { createdByType: "member" as const, createdById: "user-bob" };
    const otherAgentItem = { createdByType: "agent" as const, createdById: "agent-bob" };

    expect(canDeleteDocResource(otherMemberItem, "user-alice", "owner", agents)).toBe(true);
    expect(canDeleteDocResource(otherAgentItem, "user-alice", "owner", agents)).toBe(true);
    expect(canDeleteDocResource(otherMemberItem, "user-alice", "admin", agents)).toBe(true);
    expect(canDeleteDocResource(otherAgentItem, "user-alice", "admin", agents)).toBe(true);
  });

  it("allows regular members to delete only items they created or created by their agents", () => {
    expect(
      canDeleteDocResource({ createdByType: "member", createdById: "user-alice" }, "user-alice", "member", agents),
    ).toBe(true);
    expect(
      canDeleteDocResource({ createdByType: "member", createdById: "user-bob" }, "user-alice", "member", agents),
    ).toBe(false);
    expect(
      canDeleteDocResource({ createdByType: "agent", createdById: "agent-alice" }, "user-alice", "member", agents),
    ).toBe(true);
    expect(
      canDeleteDocResource({ createdByType: "agent", createdById: "agent-bob" }, "user-alice", "member", agents),
    ).toBe(false);
    expect(
      canDeleteDocResource({ createdByType: "agent", createdById: "agent-missing" }, "user-alice", "member", agents),
    ).toBe(false);
    expect(
      canDeleteDocResource({ createdByType: "unknown", createdById: "user-alice" }, "user-alice", "member", agents),
    ).toBe(false);
  });

  it("never lets a guest delete, even what they wrote", () => {
    expect(
      canDeleteDocResource({ createdByType: "member", createdById: "user-gia" }, "user-gia", "guest", agents),
    ).toBe(false);
  });
});
