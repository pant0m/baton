import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { click, expectFieldError, fill } from "../test-support";
import { IssuePropertiesPage } from "./issue-properties-page";
import { failure, mountSettings } from "./settings-test-support";

const date = "2026-12-05T00:00:00Z";
type WireProperty = {
  id: string; name: string; description: string; kind: string; options: string[]; position: number;
  archived_at: string | null; created_at: string; updated_at: string;
};
const wire = (id: string, name: string, kind: string, extra: Partial<WireProperty> = {}): WireProperty => ({
  id, name, kind, description: "", options: [], position: 0, archived_at: null, created_at: date, updated_at: date, ...extra,
});

function mountProperties(role: "owner" | "admin" | "member" = "owner", initial: WireProperty[] = [
  wire("severity", "Severity", "select", { options: ["Low", "High"], description: "How bad it is" }),
  wire("estimate", "Estimate", "number", { position: 1 }),
  wire("legacy", "Legacy", "text", { archived_at: date, position: 2 }),
]) {
  let properties = [...initial];
  return mountSettings(<IssuePropertiesPage />, (path, method, body) => {
    const input = (body ?? {}) as Partial<WireProperty> & { ids?: string[] };
    if (path === "/api/issue-properties" && method === "GET") return Response.json({ issue_properties: properties });
    if (path === "/api/issue-properties" && method === "POST") {
      if (properties.some(item => !item.archived_at && item.name.toLowerCase() === input.name?.toLowerCase())) {
        return failure("issue_property_name_taken");
      }
      const created = wire(`p${properties.length + 1}`, input.name ?? "", input.kind ?? "text",
        { options: input.options ?? [], description: input.description ?? "", position: properties.length });
      properties = [...properties, created];
      return Response.json(created, { status: 201 });
    }
    if (path === "/api/issue-properties/reorder") {
      properties = properties.map(item => ({ ...item, position: input.ids?.indexOf(item.id) ?? item.position }));
      return Response.json({ issue_properties: properties });
    }
    const [, , , id, action] = path.split("/");
    if (method === "PATCH") {
      properties = properties.map(item => item.id === id ? { ...item, ...input } : item);
      return Response.json(properties.find(item => item.id === id));
    }
    if (action === "archive" || action === "restore") {
      properties = properties.map(item => item.id === id ? { ...item, archived_at: action === "archive" ? date : null } : item);
      return Response.json(properties.find(item => item.id === id));
    }
    return failure("not_found", 404);
  }, role);
}

test("admins create a select property with one option per line", async () => {
  const { writes } = mountProperties("admin");
  expect(await screen.findByRole("heading", { level: 1, name: t("issuePropertiesNav") })).toBeTruthy();
  expect(await screen.findByText("How bad it is")).toBeTruthy();
  expect(screen.getByText(t("issuePropertyOptionCount", { count: 2 }))).toBeTruthy();

  click(t("issuePropertyNew"));
  const dialog = await screen.findByRole("dialog", { name: t("issuePropertyNew") });
  click(t("save"));
  expectFieldError(t("issuePropertyName"), t("issuePropertyNameRequired"));
  fill(t("issuePropertyName"), "  Team ");
  fireEvent.change(within(dialog).getByLabelText(t("issuePropertyKind")), { target: { value: "multi_select" } });
  click(t("save"));
  expectFieldError(t("issuePropertyOptions"), t("issuePropertyOptionsRequired"));
  fill(t("issuePropertyOptions"), "Platform\n\n  Growth  \n");
  fill(t("issuePropertyDescription"), " Owning team ");
  click(t("save"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{
    path: "/api/issue-properties", method: "POST",
    body: { name: "Team", kind: "multi_select", description: "Owning team", options: ["Platform", "Growth"] },
  }]);
  expect(await screen.findByText("Owning team")).toBeTruthy();
});

test("a duplicate name is reported on the name field and the type is fixed when editing", async () => {
  const { writes } = mountProperties();
  await screen.findByText("How bad it is");
  click(t("issuePropertyNew"));
  fill(t("issuePropertyName"), "severity");
  click(t("save"));
  await waitFor(() => expectFieldError(t("issuePropertyName"), t("issuePropertyNameTaken")));
  click(t("cancel"));

  click(t("issuePropertyEditNamed", { name: "Severity" }));
  const dialog = await screen.findByRole("dialog", { name: t("issuePropertyEdit") });
  expect(within(dialog).getByLabelText(t("issuePropertyKind"))).toHaveProperty("disabled", true);
  expect(within(dialog).getByText(t("issuePropertyKindFixed"))).toBeTruthy();
  expect(within(dialog).getByLabelText(t("issuePropertyOptions"))).toHaveProperty("value", "Low\nHigh");
  fill(t("issuePropertyOptions"), "Low\nMedium\nHigh");
  click(t("save"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/issue-properties/severity", method: "PATCH",
    body: { name: "Severity", description: "How bad it is", options: ["Low", "Medium", "High"] },
  });
  expect(await screen.findByText(t("issuePropertyOptionCount", { count: 3 }))).toBeTruthy();
});

test("owners reorder, archive after confirming and restore properties", async () => {
  const { writes } = mountProperties();
  await screen.findByText("How bad it is");
  click(t("moveDown", { name: "Severity" }));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/issue-properties/reorder", method: "POST", body: { ids: ["estimate", "severity"] } },
  ]));

  click(t("issuePropertyArchiveNamed", { name: "Estimate" }));
  const confirm = await screen.findByRole("dialog", { name: t("issuePropertyArchive") });
  expect(within(confirm).getByText(t("issuePropertyArchiveWarning"))).toBeTruthy();
  fireEvent.click(within(confirm).getByRole("button", { name: t("issuePropertyArchiveAction") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({ path: "/api/issue-properties/estimate/archive", method: "POST", body: undefined });
  const archived = await screen.findByRole("list", { name: t("issuePropertiesArchived") });
  await waitFor(() => expect(within(archived).getAllByRole("listitem")).toHaveLength(2));

  fireEvent.click(within(archived).getByRole("button", { name: t("issuePropertyRestoreNamed", { name: "Legacy" }) }));
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: "/api/issue-properties/legacy/restore", method: "POST", body: undefined }));
  await waitFor(() => expect(within(archived).getAllByRole("listitem")).toHaveLength(1));
});

test("the active limit disables new properties and restoring", async () => {
  const active = Array.from({ length: 20 }, (_, index) => wire(`p${index}`, `Field ${index}`, "text", { position: index }));
  mountProperties("owner", [...active, wire("old", "Old", "text", { archived_at: date })]);
  expect(await screen.findByText(t("issuePropertiesLimitReached"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("issuePropertyNew") })).toHaveProperty("disabled", true);
  expect(screen.queryByRole("button", { name: t("issuePropertyRestoreNamed", { name: "Old" }) })).toBeNull();
});

test("members see properties without management controls", async () => {
  mountProperties("member");
  expect(await screen.findByText("How bad it is")).toBeTruthy();
  expect(screen.getByText(t("issuePropertiesReadOnly"))).toBeTruthy();
  for (const name of [
    t("issuePropertyNew"), t("issuePropertyEditNamed", { name: "Severity" }), t("issuePropertyArchiveNamed", { name: "Severity" }),
    t("issuePropertyRestoreNamed", { name: "Legacy" }), t("moveDown", { name: "Severity" }),
  ]) {
    expect(screen.queryByRole("button", { name })).toBeNull();
  }
});

test("an empty workspace offers to create the first property", async () => {
  mountProperties("owner", []);
  expect(await screen.findByText(t("issuePropertiesEmpty"))).toBeTruthy();
  expect(screen.getAllByRole("button", { name: t("issuePropertyNew") })).toHaveLength(2);
});
