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
import { IssuePresenceChip } from "./issue-presence-chip";

type Options = {
  name: string;
  document: Doc;
  onSynced?: (payload: { state: boolean }) => void;
  onClose?: (payload: { event: { code: number; reason: string } }) => void;
  onAwarenessChange?: (payload: { states: Record<string, unknown>[] }) => void;
};
type PeerStates = Map<number, Record<string, unknown>>;
const providers = vi.hoisted(() => [] as { options: Options; synced: boolean; unsyncedChanges: number; states: PeerStates }[]);
const joiningPeers: PeerStates = new Map();
vi.mock("@hocuspocus/provider", () => ({
  HocuspocusProviderWebsocket: class {
    destroy() {}
  },
  HocuspocusProvider: class {
    synced = false;
    unsyncedChanges = 0;
    isAuthenticated = false;
    states = new Map(joiningPeers);
    awareness = {
      clientID: 1,
      getLocalState: () => null,
      getStates: () => this.states,
      setLocalState() {},
      setLocalStateField() {},
      on() {},
      off() {},
    };
    constructor(readonly options: Options) {
      providers.push(this);
    }
    attach() {
      this.options.onAwarenessChange?.({ states: [...this.states.values()] });
    }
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
  joiningPeers.clear();
});

const detail = IssueDetailSchema.parse({ ...issue(12), id: "issue-live", description: "Stored text", attachments: [] });
const grant = { enabled: true as const, ticket: "e30.sig", epoch: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", expires_at: 4102444800 };

function mount(onEnded = vi.fn()) {
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>
    <LiveDescription issue={detail} grant={grant} members={[]} membersReady apiBase="https://baton.test" onEnded={onEnded} />
    <IssuePresenceChip issueId={detail.id} />
  </WorkspaceGuard></AuthGuard>, { cachedMe: me });
  return onEnded;
}

const textbox = () => screen.getByRole("textbox", { name: t("issueDescription") });
const peerAvatar = () => screen.queryByRole("group", { name: t("issueLiveViewers", { names: "Bob" }) });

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
  expect(peerAvatar()).toBeTruthy();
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
  expect(peerAvatar()).toBeNull();
});

test.each(["warm", "fresh"])("returning to a %s issue session shows the stationary peer", async mode => {
  const bob = { user: { type: "member", id: "bob", name: "Bob" } };
  mount();
  await waitFor(() => expect(providers).toHaveLength(1));
  const first = providers[0]!;
  act(() => {
    first.synced = true;
    first.options.onSynced?.({ state: true });
    first.states.set(2, bob);
    first.options.onAwarenessChange?.({ states: [bob] });
  });
  expect(peerAvatar()).toBeTruthy();
  cleanup();
  if (mode === "fresh") {
    purgeLive();
    joiningPeers.set(2, bob);
  }

  mount();
  if (mode === "fresh") {
    await waitFor(() => expect(providers).toHaveLength(2));
    const next = providers[1]!;
    act(() => {
      next.synced = true;
      next.options.onSynced?.({ state: true });
    });
  }
  await waitFor(() => expect(textbox().getAttribute("contenteditable")).toBe("true"));
  expect(providers).toHaveLength(mode === "warm" ? 1 : 2);
  expect(peerAvatar()).toBeTruthy();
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
