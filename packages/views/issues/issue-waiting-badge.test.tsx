import { createApiClient } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { me, setup, workspace } from "../test-support";
import { IssueWaitingBadge } from "./issue-dependencies";

test("the waiting badge explains its prerequisites on focus and closes on Escape", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>(async input => {
    const path = new URL(String(input)).pathname;
    if (path === "/api/issues/issue-1/dependencies") return Response.json({
      waiting_on: [
        { id: "b1", identifier: "ACM-2", title: "Schema", status_key: "done", state: "satisfied" },
        { id: "b2", identifier: "ACM-3", title: "Endpoint", status_key: "in_progress", state: "waiting" },
      ],
      blocking: [],
      start_held: true,
    });
    if (path === "/api/statuses") return Response.json({ statuses: [] });
    return Response.json({ error: { code: "not_found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>
    <IssueWaitingBadge issue={{ id: "issue-1", waitingCount: 1, hasCancelledBlocker: false, startDeferred: false }} />
  </WorkspaceGuard></AuthGuard>, { api, cachedMe: me });

  const trigger = await screen.findByRole("button", { name: t("issueWaitingCount", { count: 1 }) });
  expect(fetch).not.toHaveBeenCalledWith(expect.stringContaining("/dependencies"), expect.anything());
  fireEvent.focus(trigger);
  const card = await screen.findByRole("tooltip");
  expect(await within(card).findByText(t("issueWaitingProgress", { done: 1, total: 2 }))).toBeTruthy();
  expect(within(card).getByText("Endpoint")).toBeTruthy();
  expect(within(card).queryByText("Schema")).toBeNull();
  expect(within(card).getByText(t("issueWaitingStartAuto"))).toBeTruthy();
  expect(trigger.getAttribute("aria-describedby")).toBe(card.id);

  fireEvent.keyDown(trigger, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("tooltip")).toBeNull());
});
