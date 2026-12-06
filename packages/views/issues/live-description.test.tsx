import { createMemoryStorage, IssueDetailSchema, type ApiClient } from "@baton/core";
import { decode, encode, schema } from "@baton/editor";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { IssueViewProvider } from "../shared/issue-view-provider";
import { AuthGuard } from "../shared/auth-guard";
import { me, setup, workspace } from "../test-support";
import { DescriptionEditor } from "./description-editor";
import { IssuePresenceChip } from "./issue-presence-chip";
import { issue } from "./issue-test-support";
import { mentionContent } from "./live-description-content";
import { setLiveDescriptionVisitors } from "./live-description-presence";

type Ended = (reason: string, draft?: string) => void;
const live = vi.hoisted(() => ({ ended: undefined as ((reason: string, draft?: string) => void) | undefined }));
vi.mock("./live-description", () => ({
  default: ({ onEnded }: { onEnded: Ended }) => {
    live.ended = onEnded;
    return <div data-testid="live-description" />;
  },
}));

afterEach(() => {
  live.ended = undefined;
  setLiveDescriptionVisitors("issue-1", undefined);
});

const detail = IssueDetailSchema.parse({ ...issue(12), id: "issue-1", description: "Stored text", attachments: [] });
const grant = { enabled: true as const, ticket: "a.b", epoch: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", expires_at: Math.floor(Date.now() / 1000) + 300 };

function mount(issueCollabTicket: ApiClient["issueCollabTicket"]) {
  return setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>
    <DescriptionEditor issue={detail} members={[]} membersReady apiBase="https://baton.test"
      save={vi.fn()} refetch={vi.fn(async () => detail)} />
  </WorkspaceGuard></AuthGuard>, { cachedMe: me, api: { issueCollabTicket: vi.fn(issueCollabTicket) } });
}

test("without live editing the description keeps the explicit edit flow", async () => {
  const { api } = mount(async () => ({ enabled: false }));
  await waitFor(() => expect(api.issueCollabTicket).toHaveBeenCalledWith("issue-1", { workspaceId: workspace.id }));
  expect(screen.getByText("Stored text")).toBeTruthy();
  expect(screen.getByRole("button", { name: t("issueEditDescription") })).toBeTruthy();
  expect(screen.queryByTestId("live-description")).toBeNull();
});

test("a live session replaces the edit button and an ended session falls back with the unsaved draft", async () => {
  mount(async () => grant);
  expect(await screen.findByTestId("live-description")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("issueEditDescription") })).toBeNull();
  act(() => live.ended?.("rejected", "Typed before the close"));
  const region = screen.getByRole("region", { name: t("issueDescription") });
  expect(within(region).getByRole("textbox", { name: t("issueDescription") })).toHaveProperty("value", "Typed before the close");
  expect(screen.queryByTestId("live-description")).toBeNull();
});

test("a session ended without local edits shows the saved description", async () => {
  mount(async () => grant);
  await screen.findByTestId("live-description");
  act(() => live.ended?.("archived"));
  expect(screen.getByText("Stored text")).toBeTruthy();
  expect(screen.getByRole("button", { name: t("issueEditDescription") })).toBeTruthy();
});

test("the presence chip lists the other people in the description and hides when alone", () => {
  setup(<AuthGuard><IssuePresenceChip issueId="issue-1" /></AuthGuard>, { cachedMe: me });
  expect(screen.queryByRole("group")).toBeNull();
  act(() => setLiveDescriptionVisitors("issue-1", [
    { type: "member", id: me.user.id, name: me.user.name },
    { type: "member", id: "bob", name: "Bob" },
    { type: "agent", id: "bot", name: "Dispatch Bot" },
  ]));
  const chip = screen.getByRole("group", { name: t("issueLiveViewers", { names: "Bob, Dispatch Bot" }) });
  expect(chip).toBeTruthy();
  act(() => setLiveDescriptionVisitors("issue-1", [{ type: "member", id: me.user.id, name: me.user.name }]));
  expect(screen.queryByRole("group")).toBeNull();
});

test("a picked mention is stored as the Markdown link descriptions already use", () => {
  const paragraph = (option: Parameters<typeof mentionContent>[0]) => {
    const doc = schema.nodeFromJSON({ type: "doc", content: [{ type: "paragraph", content: [
      { type: "text", text: "Ask " }, mentionContent(option),
    ] }] });
    return encode(doc);
  };
  const member = paragraph({ type: "member", id: "alice", name: "Alice [QA]" });
  expect(member).toBe("Ask [@Alice \\[QA\\]](mention://member/alice)");
  expect(encode(decode(member))).toBe(member);
  expect(paragraph({ type: "doc", id: "d1", name: "Spec" })).toBe("Ask [doc](mention://doc/d1)");
});

test("clearing a description survives reload and retains the revision of the edit", async () => {
  const storage = createMemoryStorage();
  const save = vi.fn(async () => {});
  const renderEditor = (revision: number) => setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><IssueViewProvider storage={storage}>
      <DescriptionEditor issue={{ ...detail, descriptionRevision: revision }} members={[]} membersReady apiBase=""
        save={save} refetch={vi.fn(async () => detail)} />
    </IssueViewProvider></WorkspaceGuard></AuthGuard>,
    { cachedMe: me, api: { issueCollabTicket: vi.fn(async () => ({ enabled: false as const })) } },
  );
  const first = renderEditor(2);
  fireEvent.click(await screen.findByRole("button", { name: t("issueEditDescription") }));
  fireEvent.change(screen.getByRole("textbox", { name: t("issueDescription") }), { target: { value: "" } });
  first.unmount();
  renderEditor(4);
  fireEvent.click(await screen.findByRole("button", { name: t("restoreLocalDraft") }));
  expect(screen.getByRole("textbox", { name: t("issueDescription") })).toHaveProperty("value", "");
  fireEvent.click(screen.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({ description: "", revision: 2 })));
});
