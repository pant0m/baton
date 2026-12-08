import {
  buildThemeInitScript,
  createApiClient,
  createLastWorkspaceStore,
  createOnboardingGuideStore,
  createSidebarStore,
  createThemeStore,
  getCurrentWorkspaceId,
  isThemePreference,
  shouldRetryRequest,
  THEME_STORAGE_KEY,
} from "@baton/core";
import { ApiProvider } from "@baton/views/platform/api-context";
import { ChatDraftProvider } from "@baton/views/chats/chat-draft-store";
import { IssueViewProvider } from "@baton/views/shared/issue-view-provider";
import { LanguageProvider } from "@baton/views/platform/language-provider";
import { LastWorkspaceProvider } from "@baton/views/platform/last-workspace";
import { OnboardingGuideProvider } from "@baton/views/platform/onboarding-guide";
import { SidebarProvider } from "@baton/views/layout/sidebar-provider";
import { ThemeProvider } from "@baton/views/platform/theme-provider";
import { useNavigation } from "@baton/views/platform/navigation";
import { t, useLanguage } from "@baton/views/i18n";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { lazy, useEffect, useRef, useState, type ReactNode } from "react";
import { getCsrfToken } from "./cookies";
import { getWindowDesktopBridge } from "./desktop";
import { DesktopNavigation } from "./navigation";
import { createBrowserStorage, createDurableBrowserStorage } from "./storage";

export function syncInitialThemeFromStorage(): void {
  if (typeof document === "undefined" || typeof window === "undefined") return;
  try {
    const raw = window.localStorage.getItem(THEME_STORAGE_KEY);
    if (!raw) return;
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null || !("state" in parsed)) return;
    const state: unknown = Reflect.get(parsed, "state");
    if (typeof state !== "object" || state === null || !("theme" in state)) return;
    const theme: unknown = Reflect.get(state, "theme");
    if (isThemePreference(theme) && (theme === "light" || theme === "dark")) {
      document.documentElement.dataset.theme = theme;
    }
  } catch {
    // Keep default palette if storage is unavailable or malformed.
  }
}

export const desktopThemeInitScript = buildThemeInitScript();

const WorkspaceSetupGuide = lazy(() =>
  import("@baton/views/onboarding/workspace-setup-guide").then(({ WorkspaceSetupGuide }) => ({ default: WorkspaceSetupGuide })),
);

export function Providers({ children }: { children: ReactNode }) {
  const [client] = useState(() => new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetryRequest, staleTime: 30_000, refetchOnWindowFocus: false },
      mutations: { retry: false },
    },
  }));
  const [api] = useState(() => createApiClient({
    baseUrl: "",
    getCsrfToken,
    getWorkspaceId: getCurrentWorkspaceId,
  }));
  const [storage] = useState(createBrowserStorage);
  const [chatDraftStorage] = useState(createDurableBrowserStorage);
  const [workspaces] = useState(() => createLastWorkspaceStore(storage));
  const [onboardingGuide] = useState(() => createOnboardingGuideStore(storage));
  const [sidebar] = useState(() => createSidebarStore(storage));
  const [theme] = useState(() => createThemeStore(storage));
  const activeServerUrlRef = useRef<string | null>(null);

  useEffect(() => {
    syncInitialThemeFromStorage();
  }, []);

  useEffect(() => {
    const bridge = getWindowDesktopBridge();
    if (!bridge) return;
    let active = true;

    const handleServerUrl = (nextUrl: string) => {
      if (!active) return;
      const previous = activeServerUrlRef.current;
      activeServerUrlRef.current = nextUrl;
      if (previous !== null && previous !== nextUrl) {
        client.clear();
        window.history.replaceState(null, "", "/");
        window.dispatchEvent(new PopStateEvent("popstate"));
      }
    };

    void bridge.getState().then((initial) => {
      handleServerUrl(initial.serverUrl);
    }).catch(() => {
      // Ignore bridge errors when running standalone in a browser tab.
    });

    const unsubscribe = bridge.subscribe((next) => {
      handleServerUrl(next.serverUrl);
    });

    return () => {
      active = false;
      unsubscribe();
    };
  }, [client]);

  return (
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>
        <LastWorkspaceProvider store={workspaces}>
          <IssueViewProvider storage={storage}>
            <ChatDraftProvider storage={chatDraftStorage}>
              <ThemeProvider store={theme}>
                <OnboardingGuideProvider store={onboardingGuide} renderGuide={WorkspaceSetupGuide}>
                  <SidebarProvider store={sidebar}>
                    <DesktopNavigation><DesktopLanguage>{children}</DesktopLanguage></DesktopNavigation>
                  </SidebarProvider>
                </OnboardingGuideProvider>
              </ThemeProvider>
            </ChatDraftProvider>
          </IssueViewProvider>
        </LastWorkspaceProvider>
      </ApiProvider>
    </QueryClientProvider>
  );
}

function DesktopLanguage({ children }: { children: ReactNode }) {
  const { pathname } = useNavigation();
  const language = useLanguage();
  useEffect(() => {
    document.title = t("appName");
  }, [language]);
  return <LanguageProvider publicPage={pathname === "/login" || pathname.startsWith("/invite/") || pathname.startsWith("/invites/bati_")}>{children}</LanguageProvider>;
}
