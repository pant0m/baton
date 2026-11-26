import { screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { click, fill, setup } from "../test-support";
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
  click(t("createToken"));
  await screen.findByText(token.token);
  expect(api.createToken).toHaveBeenCalledWith({ name: token.name, expiresInDays: 90 });
  expect(screen.getByRole("button", { name: t("copyToken") })).toBeTruthy();
  expect(screen.getByText(t("tokenOnce"))).toBeTruthy();
  expect(client.getMutationCache().getAll()).toEqual([]);
  click(t("close"));
  expect(screen.queryByText(token.token)).toBeNull();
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
