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
