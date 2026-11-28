import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { click, expectFieldError, fill } from "../test-support";
import { LabelsSettingsPage } from "./labels-settings-page";

const date = "2026-11-28T00:00:00Z";
type WireLabel = { id: string; name: string; color: string; description: string; created_at: string; updated_at: string };
const wire = (id: string, name: string, color: string, description = ""): WireLabel =>
  ({ id, name, color, description, created_at: date, updated_at: date });

function mountLabels(role: "owner" | "admin" | "member" = "owner", initial = [wire("bug", "Bug", "#ef4444", "Defects")]) {
  let labels = [...initial];
  const mounted = mountSettings(<LabelsSettingsPage />, (path, method, body) => {
    if (path === "/api/labels" && method === "GET") return Response.json({ labels });
    const input = (body ?? {}) as Partial<WireLabel>;
    if (path === "/api/labels" && method === "POST") {
      if (labels.some(label => label.name === input.name)) return failure("label_name_taken", 409, { field: "name" });
      const created = wire(`label-${labels.length + 1}`, input.name ?? "", input.color ?? "", input.description ?? "");
      labels = [...labels, created];
      return Response.json(created, { status: 201 });
    }
    const id = decodeURIComponent(path.split("/").at(-1) ?? "");
    if (method === "PATCH") {
      labels = labels.map(label => label.id === id ? { ...label, ...input } : label);
      return Response.json(labels.find(label => label.id === id));
    }
    if (method === "DELETE") {
      labels = labels.filter(label => label.id !== id);
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  }, role);
  return mounted;
}

const list = () => screen.getByRole("list", { name: t("labels") });

test("admins create a label from the palette with a live preview", async () => {
  const { writes } = mountLabels();
  expect(await screen.findByRole("heading", { level: 1, name: t("labels") })).toBeTruthy();
  expect(await within(await screen.findByRole("list", { name: t("labels") })).findByText("Defects")).toBeTruthy();

  click(t("labelNew"));
  const dialog = await screen.findByRole("dialog", { name: t("labelNew") });
  const swatches = within(dialog).getAllByRole("radio");
  expect(swatches).toHaveLength(10);
  expect(within(dialog).getByRole("radio", { name: t("labelSwatchRed") })).toHaveProperty("checked", true);
  expect(within(dialog).getByText(t("labelPreviewFallback"))).toBeTruthy();

  fill(t("labelName"), "  Frontend  ");
  expect(within(dialog).getByText("Frontend")).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("radio", { name: t("labelSwatchIndigo") }));
  expect(within(dialog).getByLabelText(t("labelColorHex"))).toHaveProperty("value", "#6366f1");
  fill(t("labelDescription"), "UI work");
  click(t("save"));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: "/api/labels", method: "POST", body: { name: "Frontend", color: "#6366f1", description: "UI work" } }]);
  expect(await within(list()).findByText("UI work")).toBeTruthy();
});

test("the form validates the name and hex colour and maps duplicate names to the name field", async () => {
  const { writes } = mountLabels();
  await screen.findByText("Defects");
  click(t("labelNew"));
  const dialog = await screen.findByRole("dialog", { name: t("labelNew") });
  fill(t("labelColorHex"), "12ab");
  click(t("save"));
  expectFieldError(t("labelName"), t("labelNameRequired"));
  expectFieldError(t("labelColorHex"), t("labelColorInvalid"));
  expect(writes).toEqual([]);

  fill(t("labelColorHex"), "0EA5E9");
  expect(within(dialog).getByLabelText(t("labelColorHex"))).toHaveProperty("value", "#0EA5E9");
  expect(within(dialog).getByRole("radio", { name: t("labelSwatchSky") })).toHaveProperty("checked", true);
  fill(t("labelName"), "Bug");
  click(t("save"));
  await waitFor(() => expectFieldError(t("labelName"), t("errorLabelNameTaken")));
  expect(writes).toEqual([{ path: "/api/labels", method: "POST", body: { name: "Bug", color: "#0ea5e9", description: "" } }]);
  expect(screen.getByRole("dialog", { name: t("labelNew") })).toBeTruthy();
});

test("admins edit a label in a dialog and delete it after confirming the detach warning", async () => {
  const { writes } = mountLabels("admin");
  await screen.findByText("Defects");
  click(format(t("labelEditNamed"), { name: "Bug" }));
  const dialog = await screen.findByRole("dialog", { name: t("labelEdit") });
  expect(within(dialog).getByLabelText(t("labelName"))).toHaveProperty("value", "Bug");
  fill(t("labelName"), "Defect");
  fireEvent.click(within(dialog).getByRole("radio", { name: t("labelSwatchAmber") }));
  click(t("save"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/labels/bug", method: "PATCH", body: { name: "Defect", color: "#f59e0b", description: "Defects" },
  });
  expect(await within(list()).findByText("Defect")).toBeTruthy();

  click(format(t("labelDeleteNamed"), { name: "Defect" }));
  const confirm = await screen.findByRole("dialog", { name: t("labelDelete") });
  expect(within(confirm).getByText(t("labelDeleteWarning"))).toBeTruthy();
  fireEvent.click(within(confirm).getByRole("button", { name: t("labelDelete") }));
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: "/api/labels/bug", method: "DELETE", body: undefined }));
  expect(await screen.findByText(t("labelsEmpty"))).toBeTruthy();
});

test("members see a read-only list without management controls", async () => {
  mountLabels("member", [wire("bug", "Bug", "#ef4444"), wire("ui", "UI", "#3b82f6", "Interface")]);
  expect(await screen.findByText("Interface")).toBeTruthy();
  expect(screen.getByText(t("labelsReadOnly"))).toBeTruthy();
  expect(within(list()).getAllByRole("listitem")).toHaveLength(2);
  expect(screen.queryByRole("button", { name: t("labelNew") })).toBeNull();
  expect(screen.queryByRole("button", { name: format(t("labelEditNamed"), { name: "Bug" }) })).toBeNull();
  expect(screen.queryByRole("button", { name: format(t("labelDeleteNamed"), { name: "Bug" }) })).toBeNull();
});

test("an empty workspace shows a create prompt only to admins", async () => {
  mountLabels("owner", []);
  expect(await screen.findByText(t("labelsEmpty"))).toBeTruthy();
  expect(screen.getAllByRole("button", { name: t("labelNew") })).toHaveLength(2);
  expect(screen.queryByRole("list", { name: t("labels") })).toBeNull();
});
