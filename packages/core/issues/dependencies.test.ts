// @vitest-environment node
import { expect, test, vi } from "vitest";
import { createApiClient } from "../api/client";
import { issueBody } from "./schema";

test("dependency routes encode refs and parse both sides of the relation", async () => {
  const wire = { id: "other", identifier: "BAT-2", title: "Blocker", status_key: "cancelled", state: "cancelled" };
  const fetch = vi.fn<typeof globalThis.fetch>(async (_, init) => init?.method !== "GET"
    ? new Response(null, { status: 204 })
    : Response.json({ waiting_on: [wire], blocking: [{ ...wire, state: "future" }] }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "workspace" });

  const result = await api.listIssueDependencies("BAT-1?");
  expect(result.waitingOn[0]).toEqual({ id: "other", identifier: "BAT-2", title: "Blocker", statusKey: "cancelled", state: "cancelled" });
  expect(result.blocking[0]?.state).toBe("unknown");
  expect(result.startHeld).toBe(false);
  await api.addIssueDependency("BAT-1?", "BAT-2");
  await api.removeIssueDependency("BAT-1?", "blocker/id");
  expect(fetch.mock.calls.map(([url, init]) => [new URL(String(url)).pathname, init?.method, init?.body])).toEqual([
    ["/api/issues/BAT-1%3F/dependencies", "GET", undefined],
    ["/api/issues/BAT-1%3F/dependencies", "POST", JSON.stringify({ blocker: "BAT-2" })],
    ["/api/issues/BAT-1%3F/dependencies/blocker%2Fid", "DELETE", undefined],
  ]);
});

test("creation sends dependency references", () => {
  expect(issueBody({ title: "Dependent", dependsOn: ["BAT-2", "BAT-3"] })).toMatchObject({
    title: "Dependent", depends_on: ["BAT-2", "BAT-3"],
  });
});

test("dependency lists report whether the assignee starts once prerequisites are done", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>(async () => Response.json({ waiting_on: [], blocking: [], start_held: true }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "workspace" });
  expect((await api.listIssueDependencies("BAT-1")).startHeld).toBe(true);
});
