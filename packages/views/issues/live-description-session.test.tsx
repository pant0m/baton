import { IssueDetailSchema } from "@baton/core";
import { decode } from "@baton/editor";
import { prosemirrorToYXmlFragment } from "@tiptap/y-tiptap";
import type { Doc } from "yjs";
import { act, cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { purgeLive } from "../shared/live-tickets";
import { me, setup, workspace } from "../test-support";
import { issue } from "./issue-test-support";
import LiveDescription from "./live-description";
import { useLiveDescriptionVisitors } from "./live-description-presence";

type Options = {
  name: string;
  document: Doc;
  onSynced?: (payload: { state: boolean }) => void;
  onClose?: (payload: { event: { code: number; reason: string } }) => void;
  onAwarenessChange?: (payload: { states: Record<string, unknown>[] }) => void;
};
const providers = vi.hoisted(() => [] as { options: Options; synced: boolean; unsyncedChanges: number }[]);
vi.mock("@hocuspocus/provider", () => ({
  HocuspocusProviderWebsocket: class {
    destroy() {}
  },
  HocuspocusProvider: class {
    synced = false;
    unsyncedChanges = 0;
    isAuthenticated = false;
    awareness = {
      clientID: 1,
      getLocalState: () => null,
      getStates: () => new Map(),
      setLocalState() {},
      setLocalStateField() {},
      on() {},
      off() {},
    };
    constructor(readonly options: Options) {
      providers.push(this);
    }
    attach() {}
    setAwarenessField() {}
    onMessage() {}
    destroy() {}
  },
}));

afterEach(() => {
  // Unmounting keeps a session warm; each test joins afresh.
  cleanup();
  purgeLive();
  providers.length = 0;
});

const detail = IssueDetailSchema.parse({ ...issue(12), id: "issue-live", description: "Stored text", attachments: [] });
const grant = { enabled: true as const, ticket: "e30.sig", epoch: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", expires_at: 4102444800 };

function Visitors() {
  return <output data-testid="visitors">{useLiveDescriptionVisitors("issue-live").map(v => v.name).join(",")}</output>;
}

function mount(onEnded = vi.fn()) {
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>
    <LiveDescription issue={detail} grant={grant} members={[]} membersReady apiBase="https://baton.test" onEnded={onEnded} />
    <Visitors />
  </WorkspaceGuard></AuthGuard>, { cachedMe: me });
  return onEnded;
}

const textbox = () => screen.getByRole("textbox", { name: t("issueDescription") });

test("the description joins the issue room and becomes editable once synced", async () => {
  mount();
  await waitFor(() => expect(providers).toHaveLength(1));
  const provider = providers[0]!;
  expect(provider.options.name).toBe("issue/issue-live/" + grant.epoch);
  expect(textbox().getAttribute("contenteditable")).toBe("false");
  act(() => {
    provider.synced = true;
    provider.options.onSynced?.({ state: true });
  });
  await waitFor(() => expect(textbox().getAttribute("contenteditable")).toBe("true"));
  act(() => provider.options.onAwarenessChange?.({ states: [{ user: { type: "member", id: "bob", name: "Bob" } }] }));
  expect(screen.getByTestId("visitors").textContent).toBe("Bob");
});

test("a terminal close ends the session and hands back unsaved text", async () => {
  const onEnded = mount();
  await waitFor(() => expect(providers).toHaveLength(1));
  const provider = providers[0]!;
  prosemirrorToYXmlFragment(decode("Typed live"), provider.options.document.getXmlFragment("body"));
  act(() => {
    provider.synced = true;
    provider.options.onSynced?.({ state: true });
  });
  await waitFor(() => expect(textbox().getAttribute("contenteditable")).toBe("true"));
  provider.unsyncedChanges = 1;
  act(() => provider.options.onClose?.({ event: { code: 1000, reason: "rejected" } }));
  expect(onEnded).toHaveBeenCalledWith("rejected", "Typed live", false);
  expect(screen.getByTestId("visitors").textContent).toBe("");
});

test("a session that never syncs gives way to solo editing", async () => {
  vi.useFakeTimers();
  try {
    const onEnded = mount();
    await vi.waitFor(() => expect(providers).toHaveLength(1));
    act(() => vi.advanceTimersByTime(8000));
    expect(onEnded).toHaveBeenCalledWith("sync_timeout", undefined, false);
  } finally {
    vi.useRealTimers();
  }
});
