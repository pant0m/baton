import {
  createApiClient, createLastWorkspaceStore, createMemoryStorage, createOnboardingGuideStore, createSidebarStore,
  createThemeStore, setCachedMe, type ApiClient, type Me, type StorageAdapter,
} from "@baton/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, vi } from "vitest";
import { ChatDraftProvider } from "./chats/chat-draft-store";
import { SidebarProvider } from "./layout/sidebar-provider";
import { WorkspaceSetupGuide } from "./onboarding/workspace-setup-guide";
import { ApiProvider } from "./platform/api-context";
import { NavigationProvider, type NavigationAdapter } from "./platform/navigation";
import { LastWorkspaceProvider } from "./platform/last-workspace";
import { OnboardingGuideProvider } from "./platform/onboarding-guide";
import { ThemeProvider } from "./platform/theme-provider";

afterEach(cleanup);

export const workspace = {
  id: "one", name: "Acme Inc", slug: "acme-inc", issuePrefix: "ACM", role: "owner", agentIssueCompletion: "allowed",
} as const;
export const me: Me = {
  user: { id: "alice", email: "alice@example.test", name: "Alice", aboutMe: "", avatar: "", interfaceLanguage: null, timezone: null },
  workspaces: [workspace],
};

const timestamp = "2026-11-27T00:00:00Z";
export const activeAgent = {
  id: "active-agent", workspace_id: workspace.id, runtime_id: null, name: "Dispatch Bot", description: "",
  instructions: "", model: "", thinking_level: "", env_var_keys: [], custom_args: [], max_concurrency: 1,
  archived_at: null, created_by: "alice", created_at: timestamp, updated_at: timestamp,
};
export const archivedAgent = { ...activeAgent, id: "archived-agent", name: "Retired Bot", archived_at: timestamp };

export function setup(children: ReactNode, options: {
  api?: Partial<ApiClient>;
  navigation?: Partial<NavigationAdapter>;
  lastSlug?: string;
  cachedMe?: Me;
  staleTime?: number;
  chatDraftStorage?: StorageAdapter;
  onboardingGuideStorage?: StorageAdapter;
  sidebarStorage?: StorageAdapter;
  themeStorage?: StorageAdapter;
} = {}) {
  const api = {
    ...createApiClient({
      baseUrl: "https://baton.test",
      fetch: async () => { throw new Error("Unexpected API request in view test"); },
    }),
    getAuthProviders: vi.fn<ApiClient["getAuthProviders"]>().mockResolvedValue({ emailCode: true, providers: [] }),
    sendCode: vi.fn<ApiClient["sendCode"]>().mockResolvedValue({ devCode: null, expiresIn: 300 }),
    verifyCode: vi.fn<ApiClient["verifyCode"]>().mockResolvedValue({ user: me.user, isNew: false }),
    logout: vi.fn<ApiClient["logout"]>().mockResolvedValue({ endSessionUrl: null }),
    getMe: vi.fn<ApiClient["getMe"]>().mockResolvedValue(me),
    listPersonalInvites: vi.fn<ApiClient["listPersonalInvites"]>().mockResolvedValue([]),
    updateName: vi.fn<ApiClient["updateName"]>().mockResolvedValue({ user: me.user }),
    updateMe: vi.fn<ApiClient["updateMe"]>().mockResolvedValue({ user: me.user }),
    listSessions: vi.fn<ApiClient["listSessions"]>().mockResolvedValue({ sessions: [] }),
    revokeSession: vi.fn<ApiClient["revokeSession"]>().mockResolvedValue(undefined),
    revokeOtherSessions: vi.fn<ApiClient["revokeOtherSessions"]>().mockResolvedValue({ revoked: 0 }),
    createWorkspace: vi.fn<ApiClient["createWorkspace"]>().mockResolvedValue(workspace),
    listTokens: vi.fn<ApiClient["listTokens"]>().mockResolvedValue({ tokens: [] }),
    createToken: vi.fn<ApiClient["createToken"]>(),
    revokeToken: vi.fn<ApiClient["revokeToken"]>().mockResolvedValue(undefined),
    listWebhooks: vi.fn<ApiClient["listWebhooks"]>().mockResolvedValue({ webhooks: [] }),
    createWebhook: vi.fn<ApiClient["createWebhook"]>(),
    updateWebhook: vi.fn<ApiClient["updateWebhook"]>(),
    deleteWebhook: vi.fn<ApiClient["deleteWebhook"]>().mockResolvedValue(undefined),
    testWebhook: vi.fn<ApiClient["testWebhook"]>(),
    exportRun: vi.fn<ApiClient["exportRun"]>().mockResolvedValue(""),
    ...options.api,
  };
  const navigation = {
    pathname: "/", search: "", push: vi.fn(), replace: vi.fn(), redirectExternal: vi.fn(),
    ...options.navigation,
  };
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, retryDelay: 0, staleTime: options.staleTime ?? Infinity }, mutations: { retry: false } },
  });
  if (options.cachedMe) setCachedMe(client, options.cachedMe);
  const store = createLastWorkspaceStore(createMemoryStorage());
  const chatDraftStorage = options.chatDraftStorage ?? createMemoryStorage();
  const onboardingGuideStorage = options.onboardingGuideStorage ?? createMemoryStorage();
  const onboardingGuide = createOnboardingGuideStore(onboardingGuideStorage);
  const sidebar = createSidebarStore(options.sidebarStorage ?? createMemoryStorage());
  const themeStorage = options.themeStorage ?? createMemoryStorage();
  const theme = createThemeStore(themeStorage);
  if (options.lastSlug) store.getState().setSlug(options.lastSlug);
  const result = render(
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>
        <NavigationProvider navigation={navigation}>
          <LastWorkspaceProvider store={store}>
            <ChatDraftProvider storage={chatDraftStorage}>
              <ThemeProvider store={theme}>
                <OnboardingGuideProvider store={onboardingGuide} renderGuide={WorkspaceSetupGuide}>
                  <SidebarProvider store={sidebar}>{children}</SidebarProvider>
                </OnboardingGuideProvider>
              </ThemeProvider>
            </ChatDraftProvider>
          </LastWorkspaceProvider>
        </NavigationProvider>
      </ApiProvider>
    </QueryClientProvider>,
  );
  return {
    ...result, api, navigation, store, client, chatDraftStorage,
    onboardingGuide, onboardingGuideStorage, theme, themeStorage,
  };
}

export function fill(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label, { exact: true }), { target: { value } });
}

export function click(name: string) {
  fireEvent.click(screen.getByRole("button", { name }));
}

export function expectFieldError(label: string, message: string) {
  const input = screen.getByLabelText(label, { exact: true });
  const error = screen.getByText(message);
  expect(error.id).toBeTruthy();
  expect(input.getAttribute("aria-describedby")?.split(" ")).toContain(error.id);
  expect(error.getAttribute("role")).toBe("alert");
}
