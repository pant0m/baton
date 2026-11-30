import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { ConnectRuntimeDialog } from "./connect-runtime-dialog";

test("ConnectRuntimeDialog generates and copies a 30-minute AI assistant setup prompt", async () => {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

  let calls = 0;
  mountSettings(<ConnectRuntimeDialog knownOnline={new Set()} onClose={vi.fn()} />, (path, method) => {
    if (path === "/api/runtimes" && method === "GET") {
      return Response.json({ runtimes: [] });
    }
    if (path === "/api/daemon/setup-tokens" && method === "POST") {
      calls += 1;
      return Response.json({
        id: `tok-${calls}`,
        token: `bats_secret_${calls}`,
        token_prefix: `bats_pre${calls}`,
        expires_at: "2099-12-31T00:00:00Z",
        context_url: "https://baton.test/api/daemon/setup/context",
        install_script_url: "https://baton.test/api/cli/install.sh",
        prompt: `AI setup prompt #${calls}`,
      }, { status: 201 });
    }
    return failure("not_found", 404);
  });

  const dialog = await screen.findByRole("dialog", { name: t("runtimeConnect") });
  fireEvent.click(within(dialog).getByText(t("runtimeAiSetupTitle")));
  fireEvent.click(within(dialog).getByRole("button", { name: t("runtimeAiSetupGenerate") }));

  expect(await within(dialog).findByText("AI setup prompt #1")).toBeTruthy();
  expect(within(dialog).getByText(/bats_pre1/)).toBeTruthy();

  fireEvent.click(within(dialog).getByRole("button", { name: t("runtimeAiSetupCopy") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("AI setup prompt #1"));

  fireEvent.click(within(dialog).getByRole("button", { name: t("runtimeAiSetupRegenerate") }));
  expect(await within(dialog).findByText("AI setup prompt #2")).toBeTruthy();
});
