import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { setup } from "../test-support";
import { Markdown } from "./markdown";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const member = { userId: "12345678-aaaa-4aaa-aaaa-123456789abc", name: "Ada", email: "", avatar: "", role: "member" } as const;
const source = [
  "| Name | Count | Notes |",
  "| :--- | ---: | :---: |",
  "| beta | 10 | `code b` |",
  `| alpha | 9 | [docs](https://example.test/docs) and [@Ada](mention://member/${member.userId}) |`,
  "| gamma | 100 | plain |",
  "| delta |  | blank count |",
].join("\n");

function openTable() {
  fireEvent.click(screen.getByRole("button", { name: t("richMediaTableExpand") }));
  const dialog = within(screen.getByRole("dialog", { name: t("richMediaTableTitle") }));
  const table = dialog.getByRole("table", { name: t("richMediaTableTitle") });
  const rows = () => within(table).getAllByRole("row").slice(1).map(row => within(row).getAllByRole("cell").map(cell => cell.textContent));
  return { dialog, table, rows, names: () => rows().map(row => row[1]) };
}

test("the expand button opens the table with row numbers, alignment and rendered cells", () => {
  render(<Markdown slug="acme" members={[member]} source={source} />);
  const expand = screen.getByRole("button", { name: t("richMediaTableExpand") });
  expect(expand.getAttribute("title")).toBe(t("richMediaTableExpand"));
  const { table, rows } = openTable();

  expect(within(table).getAllByRole("columnheader").slice(1).map(header => header.textContent)).toEqual(["Name", "Count", "Notes"]);
  expect(within(table).getByRole("columnheader", { name: t("richMediaTableRowNumber") }).textContent).toBe(`#${t("richMediaTableRowNumber")}`);
  expect(rows()).toEqual([
    ["1", "beta", "10", "code b"],
    ["2", "alpha", "9", "docs and @Ada"],
    ["3", "gamma", "100", "plain"],
    ["4", "delta", "", "blank count"],
  ]);
  expect(within(table).getByText("code b").tagName).toBe("CODE");
  const link = within(table).getByRole("link", { name: "docs" });
  expect(link.getAttribute("href")).toBe("https://example.test/docs");
  expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  expect(within(table).getByText("@Ada").classList.contains("bg-info-surface")).toBe(true);
  const [, , count, notes] = within(table).getAllByRole("row")[1]!.children;
  expect(count!.className).toContain("text-right");
  expect(notes!.className).toContain("text-center");
  expect(screen.getAllByRole("table")).toHaveLength(2);
});

test("column headers sort numerically ascending, descending, then back to the source order", () => {
  render(<Markdown slug="acme" members={[]} source={source} />);
  const { table, names } = openTable();
  const header = () => within(table).getByRole("columnheader", { name: "Count" });
  const sortButton = within(table).getByRole("button", { name: "Count" });

  fireEvent.click(sortButton);
  expect(header().getAttribute("aria-sort")).toBe("ascending");
  expect(names()).toEqual(["alpha", "beta", "gamma", "delta"]);
  fireEvent.click(sortButton);
  expect(header().getAttribute("aria-sort")).toBe("descending");
  expect(names()).toEqual(["gamma", "beta", "alpha", "delta"]);
  fireEvent.click(sortButton);
  expect(header().getAttribute("aria-sort")).toBeNull();
  expect(names()).toEqual(["beta", "alpha", "gamma", "delta"]);

  fireEvent.click(within(table).getByRole("button", { name: "Name" }));
  expect(names()).toEqual(["alpha", "beta", "delta", "gamma"]);
  expect(header().getAttribute("aria-sort")).toBeNull();
});

test("the filter narrows rows across cells and Copy as TSV copies the visible rows", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  render(<Markdown slug="acme" members={[]} source={source} />);
  const { dialog, rows } = openTable();
  const filter = dialog.getByRole("searchbox", { name: t("richMediaTableFilter") });

  fireEvent.change(filter, { target: { value: "  DOCS " } });
  expect(rows()).toEqual([["2", "alpha", "9", "docs and @Ada"]]);
  expect(dialog.getByRole("status").textContent).toBe(t("richMediaTableRowCount", { shown: 1, total: 4 }));
  fireEvent.click(dialog.getByRole("button", { name: t("richMediaTableCopyTsv") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("Name\tCount\tNotes\nalpha\t9\tdocs and @Ada"));
  expect(await dialog.findByRole("button", { name: t("richMediaCopied") })).toBeTruthy();

  fireEvent.change(filter, { target: { value: "nothing like this" } });
  expect(dialog.getByText(t("richMediaTableNoMatches"))).toBeTruthy();
});

test("closing returns to the page, and re-rendering the Markdown keeps an open table", () => {
  function Rerendering() {
    const [renders, setRenders] = useState(0);
    return <>
      <button type="button" onClick={() => setRenders(renders + 1)}>render again {renders}</button>
      <Markdown slug="acme" members={[]} source={source} />
    </>;
  }
  setup(<Rerendering />);
  const { dialog } = openTable();
  fireEvent.change(dialog.getByRole("searchbox", { name: t("richMediaTableFilter") }), { target: { value: "gamma" } });
  fireEvent.click(screen.getByRole("button", { name: "render again 0" }));
  expect(screen.getByRole("button", { name: "render again 1" })).toBeTruthy();
  expect((screen.getByRole("searchbox", { name: t("richMediaTableFilter") }) as HTMLInputElement).value).toBe("gamma");

  fireEvent.click(screen.getByRole("button", { name: t("close") }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getAllByRole("table")).toHaveLength(1);
});

test("an empty header cell gets a column label", () => {
  render(<Markdown slug="acme" members={[]} source={"|  | Total |\n| --- | --- |\n| a | 1 |"} />);
  const { table } = openTable();
  expect(within(table).getByRole("button", { name: t("richMediaTableColumn", { index: 1 }) })).toBeTruthy();
});
