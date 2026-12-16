// @vitest-environment node
import { expect, test } from "vitest";
import { createApiClient } from "../api/client";

test("a collaboration grant is a workspace-scoped CSRF protected write", async () => {
  const api = createApiClient({
    baseUrl: "http://test",
    getCsrfToken: () => "csrf",
    fetch: async (url, init) => {
      expect(url).toBe("http://test/api/docs/document/collab-ticket");
      expect(init?.method).toBe("POST");
      expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe(
        "workspace",
      );
      expect(new Headers(init?.headers).get("X-CSRF-Token")).toBe("csrf");
      return Response.json({ enabled: false });
    },
  });
  await expect(
    api.docCollabTicket("document", { workspaceId: "workspace" }),
  ).resolves.toEqual({ enabled: false });
});

test("CollabTicketSchema parses formation scope and falls back safely on unknown visibility values", async () => {
  const { CollabTicketSchema } = await import("../api/collab-ticket");
  const valid = CollabTicketSchema.parse({
    enabled: true,
    ticket: "payload.sig",
    epoch: "11111111-1111-4111-8111-111111111111",
    expires_at: 1900000000,
    scope: {
      visibility: "workspace",
      project_id: "22222222-2222-4222-8222-222222222222",
    },
  });
  expect(valid).toMatchObject({
    enabled: true,
    scope: {
      visibility: "workspace",
      project_id: "22222222-2222-4222-8222-222222222222",
    },
  });

  const malformedScope = CollabTicketSchema.parse({
    enabled: true,
    ticket: "payload.sig",
    epoch: "11111111-1111-4111-8111-111111111111",
    expires_at: 1900000000,
    scope: { visibility: "future_unknown_enum" },
  });
  expect(malformedScope).toMatchObject({
    enabled: true,
    scope: { visibility: "workspace" },
  });
});
