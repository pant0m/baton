import { expect, test } from "vitest";
import { MessageDraftSchema, MessagingBindingPreviewSchema, MessagingBindingsSchema } from "./message-drafts";

test("a newer draft state stays read-only and an omitted description is empty", () => {
  const wire = {
    id: "draft", title: "From chat", provider: "other-platform", status: "new_state",
    expires_at: "2026-12-12T00:00:00Z",
  };
  expect(MessageDraftSchema.parse(wire)).toMatchObject({ status: "unknown", description: "", issueId: null, provider: "other-platform" });
  expect(MessageDraftSchema.safeParse({ ...wire, title: 7 }).success).toBe(false);
  expect(MessagingBindingsSchema.safeParse({ bindings: [{ id: "binding", provider: "slack", agent_id: "agent", agent_name: "Helper", sender_id: 7 }] }).success).toBe(false);
});

test("draft issue details, binding times and preview states tolerate older and newer servers", () => {
  const draft = MessageDraftSchema.parse({
    id: "draft", title: "From chat", provider: "slack", status: "created", issue_id: "issue",
    issue_identifier: "BAT-7", issue_title: "Renamed", expires_at: "2026-12-12T00:00:00Z",
  });
  expect(draft).toMatchObject({ issueIdentifier: "BAT-7", issueTitle: "Renamed" });
  expect(MessageDraftSchema.parse({ id: "d", title: "t", provider: "slack", status: "created", expires_at: "2026-12-12T00:00:00Z" }))
    .toMatchObject({ issueIdentifier: "", issueTitle: "" });
  const [older] = MessagingBindingsSchema.parse({ bindings: [{ id: "b", provider: "slack", agent_id: "a", agent_name: "Helper", sender_id: "U1" }] }).bindings;
  expect(older).toMatchObject({ createdAt: null, agentAvailable: true });
  const [newer] = MessagingBindingsSchema.parse({ bindings: [{ id: "b", provider: "slack", agent_id: "a", agent_name: "Helper", sender_id: "U1", created_at: "2026-12-06T00:00:00Z", agent_available: false }] }).bindings;
  expect(newer).toMatchObject({ createdAt: "2026-12-06T00:00:00Z", agentAvailable: false });
  expect(MessagingBindingPreviewSchema.parse({ provider: "slack", sender_id: "U1", state: "later_state" }))
    .toMatchObject({ state: "unknown", agentName: "", senderId: "U1" });
  expect(MessagingBindingPreviewSchema.parse({ provider: "feishu", sender_id: "ou", agent_id: "a", agent_name: "Helper", state: "bound" }))
    .toMatchObject({ state: "bound", agentName: "Helper" });
});
