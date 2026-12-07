import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { activateLanguage, t } from "../i18n";
import { PluginHookSummary } from "./plugin-hook-summary";

afterEach(async () => {
  await activateLanguage("zh-CN");
  cleanup();
});

test("lists commands that will run apart from instruction text", async () => {
  render(<PluginHookSummary hooksJson={{ hooks: {
    PreComplete: [{ matcher: "*", hooks: [
      { type: "command", name: "lint", command: "npm run lint" },
      { type: "check", name: "tests", description: "Run unit tests" },
    ] }],
    Stop: [{ type: "prompt", prompt: "Confirm the changelog." }],
  } }} />);
  const commands = screen.getByRole("list", { name: t("pluginHooksCommands") });
  expect(within(commands).getByText("npm run lint")).toBeTruthy();
  const instructions = screen.getByRole("list", { name: t("pluginHooksInstructions") });
  expect(within(instructions).getByText("Run unit tests")).toBeTruthy();
  expect(t("pluginHooksRequiresCheck")).toContain("检查命令（项目的或任务的）");
  expect(within(instructions).getByText(t("pluginHooksRequiresCheck"))).toBeTruthy();
  expect(within(instructions).getByText("Confirm the changelog.")).toBeTruthy();

  await activateLanguage("en");
  expect(t("pluginHooksRequiresCheck")).toContain("check command (the project's or the issue's)");
});

test("says so when a plugin brings no command", () => {
  render(<PluginHookSummary hooksJson={{ hooks: { PreComplete: [{ type: "check", name: "tests" }] } }} />);
  expect(screen.queryByRole("list", { name: t("pluginHooksCommands") })).toBeNull();
  expect(screen.getByText(t("pluginHooksNoCommands"))).toBeTruthy();
});

test("renders nothing without hooks", () => {
  const { container } = render(<PluginHookSummary hooksJson={{}} />);
  expect(container.textContent).toBe("");
});
