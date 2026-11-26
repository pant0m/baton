import { ApiError, type ApiClient } from "@baton/core";
import { screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { click, expectFieldError, fill, me, setup } from "../test-support";
import { LoginPage } from "./login-page";

async function sendCode() {
  fill(t("email"), me.user.email);
  click(t("sendCode"));
  await screen.findByLabelText(t("verificationCode"));
}

test("requesting a code shows the dev code callout when the api returns one", async () => {
  setup(<LoginPage />, {
    api: { sendCode: vi.fn().mockResolvedValue({ devCode: "654321", expiresIn: 60 }) },
  });
  await sendCode();
  expect(screen.getByText(t("devCode").replace("{code}", "654321"))).toBeTruthy();
  const input = screen.getByLabelText(t("verificationCode"));
  expect(input.getAttribute("inputmode")).toBe("numeric");
  expect(input.getAttribute("autocomplete")).toBe("one-time-code");
});

test("no dev code callout when the api returns none", async () => {
  setup(<LoginPage />);
  await sendCode();
  const devCodePrefix = t("devCode").split("{code}")[0]!;
  expect(screen.queryByText((content) => content.startsWith(devCodePrefix))).toBeNull();
});

test("the sent-code message keeps dollar sequences in the email literal", async () => {
  setup(<LoginPage />);
  const email = "a$&b@x.com";
  fill(t("email"), email);
  click(t("sendCode"));
  expect(await screen.findByText(t("verifyEmail").replace("{email}", () => email))).toBeTruthy();
});

test.each([
  ["by default", "", "/"],
  ["to / for a login next", "?next=%2Flogin", "/"],
  ["to / for a login next with search", "?next=%2Flogin%3Fother%3D1", "/"],
  ["to a safe next path", "?next=%2Fcli-auth%3Fport%3D5000%26state%3Daaaaaaaaaaaaaaaa",
    "/cli-auth?port=5000&state=aaaaaaaaaaaaaaaa"],
  ["to / for a network-path next", "?next=%2F%2Fevil.com", "/"],
  ["to / for an absolute next", "?next=https%3A%2F%2Fevil.com", "/"],
  ["to / for a backslash next", "?next=%2F%5Cevil.com", "/"],
  ["to / for a normalized network-path next", "?next=%2Fsafe%2F..%2F%2Fevil.com", "/"],
  ["to / for a control character next", "?next=%2F%09%2Fevil.com", "/"],
])("verifying navigates %s", async (_name, search, destination) => {
  const { api, navigation } = setup(<LoginPage />, { navigation: { search } });
  await sendCode();
  fill(t("verificationCode"), "888888");
  click(t("verifyCode"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(destination));
  const button = screen.getByRole("button", { name: t("verifyCode") });
  expect(button).toHaveProperty("disabled", true);
  expect(button.getAttribute("aria-busy")).toBe("true");
  click(t("verifyCode"));
  expect(api.verifyCode).toHaveBeenCalledExactlyOnceWith(me.user.email, "888888");
});

test("401 shows one generic error and re-enables the button", async () => {
  setup(<LoginPage />, {
    api: { verifyCode: vi.fn().mockRejectedValue(new ApiError("private", { status: 401, code: "invalid_code" })) },
  });
  await sendCode();
  fill(t("verificationCode"), "888888");
  click(t("verifyCode"));
  expect(await screen.findAllByRole("alert")).toHaveLength(1);
  expectFieldError(t("verificationCode"), t("errorInvalidCode"));
  expect(screen.getByRole<HTMLButtonElement>("button", { name: t("verifyCode") }).disabled).toBe(false);
});

test("403 signup_not_allowed shows the message under the email field", async () => {
  setup(<LoginPage />, {
    api: { sendCode: vi.fn().mockRejectedValue(new ApiError("private", { status: 403, code: "signup_not_allowed" })) },
  });
  fill(t("email"), me.user.email);
  click(t("sendCode"));
  await screen.findByText(t("errorSignup"));
  expectFieldError(t("email"), t("errorSignup"));
});

test("the button is disabled while a request is pending", async () => {
  type Result = Awaited<ReturnType<ApiClient["sendCode"]>>;
  let resolveSend!: (value: Result) => void;
  const send = new Promise<Result>((resolve) => { resolveSend = resolve; });
  setup(<LoginPage />, { api: { sendCode: vi.fn().mockReturnValue(send) } });
  fill(t("email"), me.user.email);
  click(t("sendCode"));
  await waitFor(() => {
    const button = screen.getByRole<HTMLButtonElement>("button", { name: t("sendCode") });
    expect(button.disabled).toBe(true);
    expect(button.getAttribute("aria-busy")).toBe("true");
  });
  resolveSend({ devCode: null, expiresIn: 60 });
  await screen.findByLabelText(t("verificationCode"));
});

test("resending reports the retry delay and changing email clears the code step", async () => {
  const sendCodeMock = vi.fn<ApiClient["sendCode"]>()
    .mockResolvedValueOnce({ devCode: "888888", expiresIn: 60 })
    .mockRejectedValueOnce(new ApiError("private", { status: 429, code: "rate_limited", retryAfter: 15 }));
  setup(<LoginPage />, { api: { sendCode: sendCodeMock } });
  await sendCode();
  click(t("resendCode"));
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", t("errorRetryAfter").replace("{seconds}", "15"));
  click(t("changeEmail"));
  expect(screen.getByLabelText(t("email"))).toHaveProperty("value", me.user.email);
});
