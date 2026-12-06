import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t, type MessageKey } from "../i18n";
import { click, fill } from "../test-support";
import { failure, library, mountSettings, status } from "./settings-test-support";
import { StatusesPage } from "./statuses-page";

const label = (key: MessageKey, name: string) => t(key, { name });

function mount(rows = library) {
  return mountSettings(<StatusesPage />, () => Response.json({ statuses: rows }));
}

test("statuses are grouped by category in order, builtins are read-only", async () => {
  mount();
  await screen.findByText(t("statusTodo"));
  const groups = screen.getAllByRole("region");
  expect(groups.map(group => group.getAttribute("aria-labelledby")).map(id => document.getElementById(id!)?.textContent))
    .toEqual((["unstarted", "started", "done", "closed"] as const).map((key) => t(key)));
  expect(within(groups[1]!).getAllByRole("listitem").map(row => row.querySelector("strong")?.textContent))
    .toEqual(["Doing", "Review", t("statusBlocked")]);
  expect(screen.queryByRole("button", { name: label("renameStatus", "Doing") })).toBeNull();
  expect(screen.queryByRole("button", { name: label("recolorStatus", "Doing") })).toBeNull();
  expect(screen.queryByRole("button", { name: label("archiveStatus", "Doing") })).toBeNull();
});

test("a member sees no write controls", async () => {
  mountSettings(<StatusesPage />, () => Response.json({ statuses: library }), "member");
  await screen.findByText("Review");
  expect(screen.queryAllByRole("button")).toEqual([]);
});

test("creating a custom status adds it to its category", async () => {
  const added = status("testing", "Testing", "started", 4);
  let rows = library;
  const { writes } = mountSettings(<StatusesPage />, (_, method) => {
    if (method === "GET") return Response.json({ statuses: rows });
    rows = [...rows, added];
    return Response.json(added, { status: 201 });
  });
  const group = await screen.findByRole("region", { name: t("started") });
  fireEvent.click(within(group).getByRole("button", { name: t("newStatus") }));
  fill(t("statusName"), added.name + "\t");
  const color = screen.getAllByRole<HTMLInputElement>("radio")[2]!;
  fireEvent.click(color);
  click(t("save"));
  await within(group).findByText(added.name);
  expect(writes).toEqual([{ path: "/api/statuses", method: "POST",
    body: { name: added.name, category: "started", color: color.value } }]);
  expect(color.value).toMatch(/^#[0-9A-F]{6}$/);
});

test("archive of an in-use status shows the explanation", async () => {
  const { writes } = mountSettings(<StatusesPage />, (_, method) =>
    method === "GET" ? Response.json({ statuses: library }) : failure("status_in_use", 409, { details: { issue_count: 2, workflows: [{ id: "flow", name: "Release checklist", is_default: false }] } }));
  await screen.findByText("Review");
  click(label("archiveStatus", "Review"));
  expect(writes).toEqual([]);
  click(t("confirmArchiveStatus"));
  await screen.findByText(t("errorStatusInUse"));
  expect(screen.getByText("Release checklist")).toBeTruthy();
  expect(screen.getByText(t("statusUsageIssueCount", { count: 2 }))).toBeTruthy();
  expect(writes).toEqual([{ path: "/api/statuses/review", method: "DELETE", body: undefined }]);
});

test("built-ins can be reordered but not renamed", async () => {
  let rows = library;
  const { writes } = mountSettings(<StatusesPage />, (_, method) => {
    if (method === "GET") return Response.json({ statuses: rows });
    rows = rows.map(row => row.key === "backlog" ? { ...row, position: 1 } :
      row.key === "todo" ? { ...row, position: 0 } : row);
    return new Response(null, { status: 204 });
  });
  await screen.findByText(t("statusBacklog"));
  click(label("moveDown", t("statusBacklog")));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/statuses/order", method: "PUT",
    body: { category: "unstarted", keys: ["todo", "backlog"] } }]));
  expect(screen.queryByRole("button", { name: label("renameStatus", t("statusBacklog")) })).toBeNull();
});

test("an unknown-category status is shown read-only in the final group", async () => {
  mount([...library, status("other", "Other", "future")]);
  const group = await screen.findByRole("region", { name: t("unknownStatusCategory") });
  expect(screen.getAllByRole("region").at(-1)).toBe(group);
  expect(within(group).getByText("Other")).toBeTruthy();
  expect(within(group).queryAllByRole("button")).toEqual([]);
});

test("a load failure offers retry", async () => {
  let statusCalls = 0;
  const respond = vi.fn((path: string) => {
    if (path === "/api/workspace/code-settings") {
      return Response.json({
        code_settings: {
          pr_sidebar_enabled: true,
          auto_link_pr: true,
          add_co_authored_by: false,
          on_pr_merged_status_key: "",
          github_oauth_configured: false,
        },
      });
    }
    statusCalls += 1;
    return statusCalls === 1 ? failure("network", 503) : Response.json({ statuses: library });
  });
  mountSettings(<StatusesPage />, respond);
  await screen.findByRole("alert");
  click(t("retry"));
  await screen.findByText(t("statusTodo"));
  expect(statusCalls).toBe(2);
});

test("StatusesPage fetches code settings and displays PR-merged badge on the target status", async () => {
  mountSettings(<StatusesPage />, path => {
    if (path === "/api/workspace/code-settings") {
      return Response.json({
        code_settings: {
          pr_sidebar_enabled: true,
          auto_link_pr: true,
          add_co_authored_by: false,
          on_pr_merged_status_key: "done",
          github_oauth_configured: false,
        },
      });
    }
    return Response.json({ statuses: library });
  });

  expect(await screen.findByText(t("statusPrMergedBadge"))).toBeTruthy();
});

test("rename and recolour send only the edited field", async () => {
  let current = library.find(row => row.key === "review")!;
  const { writes } = mountSettings(<StatusesPage />, (_, method, body) => {
    if (method === "GET") return Response.json({ statuses: [current] });
    current = { ...current, ...(typeof body === "object" ? body : {}) };
    return Response.json(current);
  });
  await screen.findByText("Review");
  click(label("renameStatus", "Review"));
  fill(t("statusName"), "Peer Review\t");
  click(t("save"));
  await screen.findByText("Peer Review");
  click(label("recolorStatus", "Peer Review"));
  const color = screen.getAllByRole<HTMLInputElement>("radio")[3]!;
  fireEvent.click(color);
  click(t("save"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([
    { path: "/api/statuses/review", method: "PATCH", body: { name: "Peer Review" } },
    { path: "/api/statuses/review", method: "PATCH", body: { color: color.value } },
  ]);
});

test("a rejected status name is linked to its field", async () => {
  const { writes } = mountSettings(<StatusesPage />, (_, method) =>
    method === "GET" ? Response.json({ statuses: library }) : failure("validation", 400, { field: "name" }));
  await screen.findByText("Review");
  click(label("renameStatus", "Review"));
  fill(t("statusName"), "Doing");
  click(t("save"));
  const error = await screen.findByText(t("errorNameUnavailable"));
  expect(screen.getByLabelText(t("statusName")).getAttribute("aria-describedby")).toBe(error.id);
  expect(writes).toEqual([{ path: "/api/statuses/review", method: "PATCH", body: { name: "Doing" } }]);
});

test("an out-of-palette stored color is visible and the picker offers 12 colors", async () => {
  mount();
  await screen.findByText("Review");
  click(label("recolorStatus", "Review"));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getAllByRole("radio")).toHaveLength(12);
  expect(within(dialog).getByRole("radio", { name: t("swatchSlate") })).toHaveProperty("value", "#667484");
  expect(within(dialog).getByRole("status", {
    name: t("swatchCustom", { color: "#1234AB" }),
  })).toHaveProperty("textContent", "#1234AB");
  expect(within(dialog).getByRole("button", { name: t("save") })).toHaveProperty("disabled", true);
});

test("known built-in names are localized and custom or unknown built-in names are kept", async () => {
  mount([...library, status("custom", "Custom status", "started", 4), status("future", "Future built-in", "started", 5, true)]);
  await screen.findByText(t("statusTodo"));
  expect(screen.queryByText("Todo")).toBeNull();
  expect(screen.getByText("Custom status")).toBeTruthy();
  expect(screen.getByText("Future built-in")).toBeTruthy();
  expect(screen.getByRole("button", { name: label("moveUp", t("statusTodo")) })).toBeTruthy();
});

test("status reorder shows the submitted order while pending and rolls back on error", async () => {
  let finish!: (response: Response) => void;
  const { writes } = mountSettings(<StatusesPage />, (_, method) => method === "GET"
    ? Response.json({ statuses: library })
    : new Promise<Response>(resolve => { finish = resolve; }));
  const group = await screen.findByRole("region", { name: t("started") });
  const order = () => within(group).getAllByRole("listitem").map(item => item.querySelector("strong")?.textContent);
  click(label("moveUp", "Review"));
  await within(group).findByText(t("saving"));
  expect(order().slice(0, 2)).toEqual(["Review", "Doing"]);
  expect(writes).toEqual([{ path: "/api/statuses/order", method: "PUT", body: {
    category: "started", keys: ["review", "doing", "blocked"],
  } }]);
  const up = within(group).getByRole("button", { name: label("moveUp", "Review") });
  const down = within(group).getByRole("button", { name: label("moveDown", "Review") });
  expect(document.activeElement).toBe(down);
  expect(up.getAttribute("aria-disabled")).toBe("true");
  finish(failure("network", 503));
  await within(group).findByText(t("errorNetwork"));
  expect(order().slice(0, 2)).toEqual(["Doing", "Review"]);
});

test("a whitespace-only status name is required before saving", async () => {
  const { writes } = mount();
  await screen.findByText("Review");
  click(label("renameStatus", "Review"));
  fill(t("statusName"), " \t");
  click(t("save"));
  const error = screen.getByRole("alert");
  expect(error.textContent).toBe(t("statusNameRequired"));
  expect(screen.getByLabelText(t("statusName")).getAttribute("aria-describedby")).toBe(error.id);
  expect(writes).toEqual([]);
});
