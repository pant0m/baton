import { ApiError, cliAuthCallbackUrl } from "@baton/core";
import { screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import type { NavigationAdapter } from "../platform/navigation";
import { click, setup } from "../test-support";
import { CliAuthPage } from "./cli-auth-page";

const state = "aaaaaaaaaaaaaaaa";
const navigation = { search: `?port=5000&state=${state}&name=Workstation` };

function expectNoNavigation({ redirectExternal, replace, push }: NavigationAdapter) {
  expect(redirectExternal).not.toHaveBeenCalled();
  expect(replace).not.toHaveBeenCalled();
  expect(push).not.toHaveBeenCalled();
}

test("a valid link shows the device name and both buttons", () => {
  const { api } = setup(<CliAuthPage />, { navigation });
  expect(screen.getByText(t("cliRequest").replace("{name}", "Workstation"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("authorize") })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("cancel") })).toBeTruthy();
  expect(api.createToken).not.toHaveBeenCalled();
});

test("the authorization prompt keeps dollar sequences in the device name literal", () => {
  const name = "$1";
  setup(<CliAuthPage />, {
    navigation: { search: `?port=5000&state=${state}&name=${encodeURIComponent(name)}` },
  });
  expect(screen.getByText(t("cliRequest").replace("{name}", () => name))).toBeTruthy();
});

test("authorize creates a 90-day token named after the device and redirects to 127.0.0.1", async () => {
  const created = {
    id: "key", name: "CLI (Workstation)", prefix: "prefix", token: "full-value",
    expiresAt: "2027-03-01T00:00:00Z", createdAt: "2026-11-26T00:00:00Z",
  };
  const result = setup(<CliAuthPage />, {
    navigation, api: { createToken: vi.fn().mockResolvedValue(created) },
  });
  click(t("authorize"));
  await waitFor(() => expect(result.navigation.redirectExternal)
    .toHaveBeenCalledWith(cliAuthCallbackUrl(5000, state, created.token, created.expiresAt)));
  expect(new URL(vi.mocked(result.navigation.redirectExternal).mock.calls[0]![0]).hostname).toBe("127.0.0.1");
  expect(result.api.createToken).toHaveBeenCalledWith({ name: "CLI (Workstation)", expiresInDays: 90 });
  expect(screen.queryByText(created.token)).toBeNull();
});

test("cancel creates no token and does not redirect", () => {
  const result = setup(<CliAuthPage />, { navigation });
  click(t("cancel"));
  expect(screen.getByText(t("cancelled"))).toBeTruthy();
  expect(result.api.createToken).not.toHaveBeenCalled();
  expectNoNavigation(result.navigation);
});

test.each(["8080@evil.com", "80"])("an invalid port %s shows an invalid-link message and creates no token", (port) => {
  const result = setup(<CliAuthPage />, { navigation: { search: `?port=${port}&state=${state}` } });
  expect(screen.getByText(t("cliInvalid"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("authorize") })).toBeNull();
  expect(result.api.createToken).not.toHaveBeenCalled();
  expectNoNavigation(result.navigation);
});

test("a failed token creation shows an error and does not redirect", async () => {
  const result = setup(<CliAuthPage />, {
    navigation,
    api: { createToken: vi.fn().mockRejectedValue(new ApiError("private", { status: 403, code: "forbidden" })) },
  });
  click(t("authorize"));
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", t("errorForbidden"));
  expectNoNavigation(result.navigation);
});

test("remote pairing code mode shows the pairing code, approves via server session, and never redirects externally", async () => {
  const code = "ABCD-EFGH-JKLM-NPQR";
  const getCliRemoteLogin = vi.fn().mockResolvedValue({
    deviceName: "SSH Devbox",
    status: "pending",
    expiresAt: "2026-12-31T00:00:00Z",
  });
  const approveCliRemoteLogin = vi.fn().mockResolvedValue({
    deviceName: "SSH Devbox",
    status: "approved",
    expiresAt: "2026-12-31T00:00:00Z",
  });
  const result = setup(<CliAuthPage />, {
    navigation: { search: `?remote=${code.toLowerCase()}` },
    api: { getCliRemoteLogin, approveCliRemoteLogin },
  });

  expect(await screen.findByTestId("cli-remote-code")).toHaveProperty("textContent", code);
  expect(screen.getByText(t("cliRemoteRequest", { name: "SSH Devbox" }))).toBeTruthy();

  click(t("authorize"));
  await waitFor(() => expect(approveCliRemoteLogin).toHaveBeenCalledWith(code));
  expect(await screen.findByText(t("cliRemoteApproved"))).toBeTruthy();
  expect(result.api.createToken).not.toHaveBeenCalled();
  expectNoNavigation(result.navigation);
});

test("remote pairing handles cancellation, 404, and rejects mixed local+remote query params", async () => {
  const code = "ABCD-EFGH-JKLM-NPQR";
  const cancelCliRemoteLogin = vi.fn().mockResolvedValue({
    deviceName: "SSH Devbox",
    status: "cancelled",
    expiresAt: "2026-12-31T00:00:00Z",
  });
  const cancelledSetup = setup(<CliAuthPage />, {
    navigation: { search: `?remote=${code}` },
    api: {
      getCliRemoteLogin: vi.fn().mockResolvedValue({
        deviceName: "SSH Devbox",
        status: "pending",
        expiresAt: "2026-12-31T00:00:00Z",
      }),
      cancelCliRemoteLogin,
    },
  });
  await screen.findByTestId("cli-remote-code");
  click(t("cancel"));
  await waitFor(() => expect(cancelCliRemoteLogin).toHaveBeenCalledWith(code));
  expect(await screen.findByText(t("cliRemoteCancelled"))).toBeTruthy();
  cancelledSetup.unmount();

  const notFoundSetup = setup(<CliAuthPage />, {
    navigation: { search: `?remote=${code}` },
    api: {
      getCliRemoteLogin: vi.fn().mockRejectedValue(new ApiError("missing", { status: 404, code: "not_found" })),
    },
  });
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", t("cliRemoteNotFound"));
  notFoundSetup.unmount();

  const mixed = setup(<CliAuthPage />, {
    navigation: { search: `?remote=${code}&port=5000&state=${state}` },
  });
  expect(screen.getByText(t("cliInvalid"))).toBeTruthy();
  expectNoNavigation(mixed.navigation);
});
