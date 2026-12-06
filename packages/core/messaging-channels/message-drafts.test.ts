import { expect, test } from "vitest";
import { MessageDraftSchema, MessagingBindingsSchema } from "./message-drafts";

test("a newer draft state stays read-only and an omitted description is empty", () => {
  const wire = {
    id: "draft", title: "From chat", provider: "other-platform", status: "new_state",
    expires_at: "2026-12-12T00:00:00Z",
  };
  expect(MessageDraftSchema.parse(wire)).toMatchObject({ status: "unknown", description: "", issueId: null, provider: "other-platform" });
  expect(MessageDraftSchema.safeParse({ ...wire, title: 7 }).success).toBe(false);
  expect(MessagingBindingsSchema.safeParse({ bindings: [{ id: "binding", provider: "slack", agent_id: "agent", agent_name: "Helper", sender_id: 7 }] }).success).toBe(false);
});
