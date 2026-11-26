import { ApiError } from "@baton/core";
import { createEvent, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { click, expectFieldError, fill, setup } from "../test-support";
import { TokensPage } from "./tokens-page";

beforeAll(() => {
  // jsdom models <dialog> without its native modal methods.
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { value(this: HTMLDialogElement) { this.open = true; } },
    close: { value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const token = {
  id: "key", name: "Laptop", prefix: "bt_prefix", token: "bt_full_value",
  expiresAt: null, lastUsedAt: null, createdAt: "2026-11-26T12:00:00Z",
};

test("creating a token shows the full value once with the default 90 days selected", async () => {
  const { api, client } = setup(<TokensPage />, {
    api: { createToken: vi.fn().mockResolvedValue(token) },
  });
  await screen.findByText(t("tokensEmpty"));
  click(t("newToken"));
  expect(screen.getByLabelText(t("tokenExpiry"))).toHaveProperty("value", "90");
  fill(t("tokenName"), token.name);
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: t("createToken") }));
  await screen.findByText(token.token);
  expect(api.createToken).toHaveBeenCalledWith({ name: token.name, expiresInDays: 90 });
  expect(screen.getByRole("button", { name: t("copyToken") })).toBeTruthy();
  expect(screen.getByText(t("tokenOnce"))).toBeTruthy();
  expect(client.getMutationCache().getAll()).toEqual([]);
  click(t("close"));
  expect(screen.queryByText(token.token)).toBeNull();
});

test.each(["cancel", "close"])("a native %s discards the plaintext and allows a fresh dialog", async (eventType) => {
  setup(<TokensPage />, { api: { createToken: vi.fn().mockResolvedValue(token) } });
  await screen.findByText(t("tokensEmpty"));
  click(t("newToken"));
  fill(t("tokenName"), token.name);
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: t("createToken") }));
  await screen.findByText(token.token);

  const dialog = screen.getByRole<HTMLDialogElement>("dialog", { name: t("tokenCreated") });
  if (eventType === "close") dialog.close();
  fireEvent(dialog, new Event(eventType, { cancelable: eventType === "cancel" }));
  expect(dialog.isConnected).toBe(false);
  expect(screen.queryByText(token.token)).toBeNull();

  click(t("newToken"));
  expect(screen.getByRole("dialog", { name: t("newToken") })).toBeTruthy();
  expect(screen.getByLabelText(t("tokenName"))).toHaveProperty("value", "");
  expect(screen.queryByText(token.token)).toBeNull();
});

test("the token dialog stays open while creation is pending", async () => {
  let finish!: (result: typeof token) => void;
  const creation = new Promise<typeof token>((resolve) => { finish = resolve; });
  setup(<TokensPage />, { api: { createToken: vi.fn().mockReturnValue(creation) } });
  await screen.findByText(t("tokensEmpty"));
  click(t("newToken"));
  fill(t("tokenName"), token.name);
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: t("createToken") }));

  const dialog = screen.getByRole<HTMLDialogElement>("dialog", { name: t("newToken") });
  const cancel = createEvent("cancel", dialog, { cancelable: true });
  fireEvent(dialog, cancel);
  expect(cancel.defaultPrevented).toBe(true);
  expect(screen.getByRole("button", { name: t("cancel") })).toHaveProperty("disabled", true);
  expect(dialog.open).toBe(true);

  dialog.close();
  fireEvent(dialog, new Event("close"));
  expect(dialog.open).toBe(true);
  finish(token);
  await screen.findByText(token.token);
});

test("the list never renders a full token", async () => {
  setup(<TokensPage />, { api: { listTokens: vi.fn().mockResolvedValue({ tokens: [token] }) } });
  await screen.findByText(token.prefix);
  expect(screen.getByText(token.name)).toBeTruthy();
  expect(screen.queryByText(token.token)).toBeNull();
});

test("revoke asks for confirmation before calling the api", async () => {
  const { api } = setup(<TokensPage />, {
    api: { listTokens: vi.fn().mockResolvedValue({ tokens: [token] }) },
  });
  await screen.findByText(token.name);
  click(t("revokeToken"));
  expect(api.revokeToken).not.toHaveBeenCalled();
  expect(screen.getByRole("dialog", { name: t("confirmRevoke") })).toBeTruthy();
  click(t("cancel"));
  expect(api.revokeToken).not.toHaveBeenCalled();
  click(t("revokeToken"));
  expect(within(screen.getByRole("dialog", { name: t("confirmRevoke") })).getByText(token.name)).toBeTruthy();
  click(t("confirmRevoke"));
  await waitFor(() => expect(api.revokeToken).toHaveBeenCalledWith(token.id));
});

test("token name validation uses the generic field message", async () => {
  setup(<TokensPage />, { api: { createToken: vi.fn().mockRejectedValue(
    new ApiError("invalid", { status: 400, code: "validation", field: "name" }),
  ) } });
  await screen.findByText(t("tokensEmpty"));
  click(t("newToken"));
  fill(t("tokenName"), token.name);
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: t("createToken") }));
  await screen.findByText(t("errorValidation"));
  expectFieldError(t("tokenName"), t("errorValidation"));
});
