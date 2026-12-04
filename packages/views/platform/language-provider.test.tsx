import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { authKeys, createApiClient } from "@baton/core";
import { afterEach, expect, test, vi } from "vitest";
import { activateLanguage, t, useLanguage } from "../i18n";
import { ApiProvider } from "./api-context";
import { LanguageProvider } from "./language-provider";

afterEach(async () => {
  cleanup();
  vi.restoreAllMocks();
  await activateLanguage("zh-CN");
});

function Probe() {
  useLanguage();
  return <label>{t("issues")}<input /></label>;
}

test("a saved language updates mounted consumers and the document, preserving local input", async () => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["zh-CN"]);
  const api = createApiClient({ baseUrl: "https://baton.test" });
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  const identity = { user: { id: "u", name: "Alice", email: "alice@example.test", interfaceLanguage: "zh-CN" }, workspaces: [] };
  client.setQueryData(authKeys.me, identity);
  render(<QueryClientProvider client={client}><ApiProvider api={api}>
    <LanguageProvider><Probe /></LanguageProvider>
  </ApiProvider></QueryClientProvider>);
  const input = await screen.findByRole("textbox", { name: "任务" });
  fireEvent.change(input, { target: { value: "Draft stays here" } });

  act(() => {
    client.setQueryData(authKeys.me, { ...identity, user: { ...identity.user, interfaceLanguage: "en" } });
  });
  const translated = await screen.findByRole("textbox", { name: "Issues" });
  expect(translated).toBe(input);
  expect((translated as HTMLInputElement).value).toBe("Draft stays here");
  expect(document.documentElement.lang).toBe("en");
});

test("first authenticated use saves the detected language only if the account has none", async () => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["en-AU", "zh-CN"]);
  const user = { id: "u", name: "Alice", email: "alice@example.test" };
  let preference: "en" | undefined;
  const fetch = vi.fn<typeof globalThis.fetch>(async (_url, init) => {
    if (init?.method === "PATCH") {
      expect(JSON.parse(String(init.body))).toEqual({ interface_language: "en", interface_language_if_unset: true });
      preference = "en";
    }
    return Response.json({ user: { ...user, interface_language: preference }, workspaces: [] });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><ApiProvider api={api}>
    <LanguageProvider><Probe /></LanguageProvider>
  </ApiProvider></QueryClientProvider>);
  expect(await screen.findByRole("textbox", { name: "Issues" })).toBeTruthy();
  await waitFor(() => expect(client.getQueryData(authKeys.me)).toMatchObject({ user: { interfaceLanguage: "en" } }));
  expect(fetch.mock.calls.filter(([, init]) => init?.method === "PATCH")).toHaveLength(1);
});

test("a public page follows the first browser language without querying the account", async () => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["en-GB", "zh-CN"]);
  const fetch = vi.fn<typeof globalThis.fetch>();
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><ApiProvider api={api}>
    <LanguageProvider publicPage><Probe /></LanguageProvider>
  </ApiProvider></QueryClientProvider>);
  expect(await screen.findByRole("textbox", { name: "Issues" })).toBeTruthy();
  expect(document.documentElement.lang).toBe("en");
  expect(fetch).not.toHaveBeenCalled();
});
