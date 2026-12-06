import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { KeyboardShortcutsDialog } from "../layout/keyboard-shortcuts-dialog";
import { setup } from "../test-support";
import { issue, mountIssues, switchLayout } from "./issue-test-support";
import { IssuesPage } from "./issues-page";

test("arrow keys move the board cursor between columns and leave the list alone", async () => {
  mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "Plan" }), issue(2, "todo", { title: "Draft" }), issue(3, "done", { title: "Ship" })],
  });
  const card = (title: string) => screen.getByRole("link", { name: title }).closest("li")!;
  await screen.findByRole("link", { name: "Ship" });

  fireEvent.keyDown(window, { key: "ArrowRight" });
  expect(document.querySelector("[data-keyboard-focused]")).toBeNull();
  fireEvent.keyDown(window, { key: "j" });
  fireEvent.keyDown(window, { key: "j" });
  expect(card("Draft").getAttribute("data-keyboard-focused")).toBe("true");
  // The empty Review column between them is skipped and the shorter column keeps its last card.
  fireEvent.keyDown(window, { key: "ArrowRight" });
  expect(card("Ship").getAttribute("data-keyboard-focused")).toBe("true");
  fireEvent.keyDown(window, { key: "ArrowRight" });
  expect(card("Ship").getAttribute("data-keyboard-focused")).toBe("true");
  fireEvent.keyDown(window, { key: "ArrowLeft" });
  expect(card("Plan").getAttribute("data-keyboard-focused")).toBe("true");

  await switchLayout("issueListView");
  fireEvent.keyDown(window, { key: "ArrowRight" });
  expect(card("Plan").getAttribute("data-keyboard-focused")).toBe("true");

});

test("the shortcut sheet lists the column move", () => {
  setup(<KeyboardShortcutsDialog onClose={() => undefined} />);
  const sheet = screen.getByRole("dialog", { name: t("shortcutsDialogTitle") });
  expect(within(sheet).getByText(t("shortcutIssueFocusColumn"))).toBeTruthy();
});
