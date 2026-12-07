// @vitest-environment jsdom
import { workKeys, type Agent, type ChatDetail, type ChatMessage, type Member, type Run, type Runtime } from "@baton/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { CommentEditor } from "../issues/comment-editor";
import {
  VoiceDictationButton,
  type SpeechRecognitionErrorEventLike,
  type SpeechRecognitionEventLike,
  type SpeechRecognitionInstanceLike,
} from "../shared/voice-dictation-button";
import {
  addWorkspaceVocabularyTerm,
  applyVocabularyCorrections,
  getWorkspaceVocabulary,
  voiceVocabularyStorageKey,
} from "../shared/voice-vocabulary-store";
import { ChatConversationPane, useChatConversation } from "./chat-conversation";
import { ChatDraftProvider } from "./chat-draft-store";
import { ChatFollowUpChips, followUpCardShift } from "./chat-followup-chips";

type StubWorkspace = {
  id: string;
  slug: string;
  name: string;
  role: "owner" | "admin" | "member";
};

let currentWorkspace: StubWorkspace = {
  id: "ws-1",
  slug: "acme",
  name: "Acme",
  role: "owner",
};

let currentApi: Record<string, unknown> = {};

vi.mock("../platform/api-context", () => ({
  useApi: () => currentApi,
  useOptionalApi: () => currentApi,
}));

vi.mock("../platform/workspace-guard", () => ({
  useWorkspace: () => currentWorkspace,
  useOptionalWorkspace: () => currentWorkspace,
  useIsGuest: () => false,
}));

vi.mock("../platform/auth-context", () => ({
  useAuth: () => ({
    me: {
      user: {
        id: "user-1",
        name: "Alice",
        email: "alice@example.com",
      },
    },
  }),
}));

vi.mock("../platform/navigation", () => ({
  useNavigation: () => ({
    pathname: "/acme/chats/chat-1",
    search: "",
    navigate: vi.fn(),
    replace: vi.fn(),
  }),
  NavigationLink: ({ href, children }: { href: string; children: ReactNode }) => (
    <a href={href}>{children}</a>
  ),
}));

class MockSpeechRecognition implements SpeechRecognitionInstanceLike {
  static instances: MockSpeechRecognition[] = [];

  lang = "";
  continuous = false;
  interimResults = false;
  onresult: ((event: SpeechRecognitionEventLike) => void) | null = null;
  onerror: ((event: SpeechRecognitionErrorEventLike) => void) | null = null;
  onend: (() => void) | null = null;

  start = vi.fn();
  stop = vi.fn(() => {
    this.onend?.();
  });
  abort = vi.fn();

  constructor() {
    MockSpeechRecognition.instances.push(this);
  }

  emitFinalTranscript(transcript: string) {
    this.onresult?.({
      resultIndex: 0,
      results: {
        length: 1,
        0: {
          isFinal: true,
          length: 1,
          0: { transcript, confidence: 0.98 },
        },
      },
    });
  }

  emitInterimTranscript(transcript: string) {
    this.onresult?.({
      resultIndex: 0,
      results: {
        length: 1,
        0: {
          isFinal: false,
          length: 1,
          0: { transcript, confidence: 0.5 },
        },
      },
    });
  }

  emitError(error: string) {
    this.onerror?.({ error });
  }
}

type SpeechWindowGlobal = Window & {
  SpeechRecognition?: unknown;
  webkitSpeechRecognition?: unknown;
};

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
}

function makeMessage(overrides: Partial<ChatMessage> & Pick<ChatMessage, "id" | "role" | "turnSeq">): ChatMessage {
  return {
    chatId: "chat-1",
    workspaceId: "ws-1",
    authorType: overrides.role === "user" ? "member" : "agent",
    authorId: overrides.role === "user" ? "user-1" : "agent-1",
    runId: overrides.role === "assistant" ? "run-done-1" : null,
    wakeupId: null,
    steeredRunId: null,
    attachments: [],
    status: "committed",
    body: overrides.role === "assistant" ? "Audit complete. Three endpoints require validation." : "Run audit",
    createdAt: "2026-12-01T10:00:00.000Z",
    updatedAt: "2026-12-01T10:00:05.000Z",
    ...overrides,
  };
}

function makeChatDetail(overrides: Partial<ChatDetail> = {}): ChatDetail {
  return {
    chat: {
      id: "chat-1",
      workspaceId: "ws-1",
      ownerUserId: "user-1",
      agentId: "agent-1",
      title: "Security Audit",
      visibility: "private",
      autoMode: false,
      pendingWakeups: 0,
      nextTurnSeq: 3,
      pendingDraftRecovery: null,
      archivedAt: null,
      createdAt: "2026-12-01T09:59:00.000Z",
      updatedAt: "2026-12-01T10:00:05.000Z",
    },
    messages: [
      makeMessage({ id: "msg-1", role: "user", turnSeq: 1, body: "Audit our API handlers" }),
      makeMessage({ id: "msg-2", role: "assistant", turnSeq: 2, body: "Found two missing auth checks." }),
    ],
    runSummaries: [],
    draftAttachments: [],
    activeRun: null,
    queuedRuns: [],
    pendingDraftRecovery: null,
    nextBeforeTurnSeq: null,
    ...overrides,
  };
}

const DEFAULT_AGENT: Agent = {
  id: "agent-1",
  workspaceId: "ws-1",
  name: "ObserverWard",
  role: "Security Scanner",
  model: "claude-sonnet-4-5",
  runtimeId: "rt-1",
  isChiefOfStaff: false,
  avatar: null,
  archivedAt: null,
  createdAt: "2026-12-01T00:00:00.000Z",
  updatedAt: "2026-12-01T00:00:00.000Z",
} as unknown as Agent;

const DEFAULT_RUNTIME: Runtime = {
  id: "rt-1",
  workspaceId: "ws-1",
  ownerUserId: "user-1",
  machineName: "mac-studio",
  online: true,
} as unknown as Runtime;

const DEFAULT_MEMBER: Member = {
  userId: "user-1",
  name: "Alice",
  email: "alice@example.com",
  role: "owner",
  avatar: null,
} as unknown as Member;

function LiveConversationHarness() {
  const conversation = useChatConversation("chat-1");
  if (!conversation.chat) return null;
  return <ChatConversationPane conversation={conversation} />;
}

function renderLiveConversation(queryClient: QueryClient) {
  return render(
    <QueryClientProvider client={queryClient}>
      <ChatDraftProvider storage={window.localStorage}>
        <LiveConversationHarness />
      </ChatDraftProvider>
    </QueryClientProvider>,
  );
}

describe("Phase 4: Chat Follow-up Suggestions & Workspace Voice Dictation", () => {
  beforeEach(() => {
    window.localStorage.clear();
    MockSpeechRecognition.instances = [];
    document.documentElement.lang = "zh-CN";
    delete (window as SpeechWindowGlobal).SpeechRecognition;
    delete (window as SpeechWindowGlobal).webkitSpeechRecognition;

    currentWorkspace = {
      id: "ws-1",
      slug: "acme",
      name: "Acme",
      role: "owner",
    };

    currentApi = {
      getChat: vi.fn().mockResolvedValue(makeChatDetail()),
      listAgents: vi.fn().mockResolvedValue({ agents: [DEFAULT_AGENT] }),
      listRuntimes: vi.fn().mockResolvedValue({ runtimes: [DEFAULT_RUNTIME] }),
      listMembers: vi.fn().mockResolvedValue({ members: [DEFAULT_MEMBER], truncated: false }),
      listChatWakeups: vi.fn().mockResolvedValue({ wakeups: [] }),
      sendChatMessage: vi.fn().mockResolvedValue({ message: makeMessage({ id: "msg-3", role: "user", turnSeq: 3 }) }),
    };
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("renders up to 3 follow-up chips on a completed assistant turn and reveals full prompt on hover and focus", async () => {
    const listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [
        {
          id: "sug-1",
          label: "Patch auth middleware",
          prompt: "Generate a concrete patch for the two missing authentication middleware guards.",
        },
        {
          id: "sug-2",
          label: "Write regression tests",
          prompt: "Add Vitest integration tests covering unauthenticated and expired token requests.",
        },
        {
          id: "sug-3",
          label: "Summarize risk impact",
          prompt: "Draft a concise severity breakdown suitable for the release readiness checklist.",
        },
        {
          id: "sug-4",
          label: "Fourth overflow chip",
          prompt: "This fourth suggestion should be capped at 3 chips.",
        },
      ],
    });
    currentApi.listChatSuggestions = listChatSuggestions;

    const queryClient = createTestQueryClient();
    renderLiveConversation(queryClient);

    const group = await screen.findByRole("group", { name: t("chatFollowUpGroupLabel") });
    expect(group).toBeTruthy();
    expect(listChatSuggestions).toHaveBeenCalledWith("chat-1", expect.objectContaining({ workspaceId: "ws-1" }));
    expect(
      queryClient.getQueryData(workKeys.chatSuggestions("ws-1", "chat-1", "msg-2")),
    ).toBeDefined();

    // Caps at 3 suggestions
    expect(screen.getByText("Patch auth middleware")).toBeTruthy();
    expect(screen.getByText("Write regression tests")).toBeTruthy();
    expect(screen.getByText("Summarize risk impact")).toBeTruthy();
    expect(screen.queryByText("Fourth overflow chip")).toBeNull();

    // The resting row has one control per suggestion and no card.
    expect(within(group).getAllByRole("button")).toHaveLength(3);
    const fullPrompt1 = "Generate a concrete patch for the two missing authentication middleware guards.";
    expect(screen.queryByText(fullPrompt1)).toBeNull();

    // Hovering opens a card with the full, selectable prompt and edit and send actions.
    const chip1SendBtn = screen.getByRole("button", {
      name: t("chatFollowUpSendAria", { label: "Patch auth middleware" }),
    });
    fireEvent.mouseEnter(chip1SendBtn.parentElement!);
    const card = await screen.findByRole("group", { name: t("chatFollowUpPreviewHeading") });
    expect(within(card).getByText(fullPrompt1).closest(".pointer-events-none")).toBeNull();
    expect(within(card).getByRole("button", { name: t("chatFollowUpEdit") })).toBeTruthy();
    expect(within(card).getByRole("button", { name: t("chatSend") })).toBeTruthy();
    expect(chip1SendBtn.getAttribute("aria-describedby")).toBe(within(card).getByText(fullPrompt1).id);

    // Leaving the chip closes the card.
    fireEvent.mouseLeave(chip1SendBtn.parentElement!);
    await waitFor(() => expect(screen.queryByText(fullPrompt1)).toBeNull());

    // Keyboard focus opens it too, Tab reaches its actions, Escape closes it and returns focus to the chip.
    fireEvent.focus(chip1SendBtn);
    const focusedCard = screen.getByRole("group", { name: t("chatFollowUpPreviewHeading") });
    const editInCard = within(focusedCard).getByRole("button", { name: t("chatFollowUpEdit") });
    fireEvent.blur(chip1SendBtn, { relatedTarget: editInCard });
    editInCard.focus();
    expect(screen.getByText(fullPrompt1)).toBeTruthy();
    fireEvent.keyDown(editInCard, { key: "Escape" });
    expect(screen.queryByText(fullPrompt1)).toBeNull();
    expect(document.activeElement).toBe(chip1SendBtn);
  });

  it("labels the follow-up row after a divider, also while it loads, and opens a card only for a resting pointer", async () => {
    let pending = true;
    currentApi.listChatSuggestions = vi.fn().mockImplementation(async () => pending
      ? { messageId: "msg-2", canRefresh: false, pending: true, suggestions: [] }
      : { messageId: "msg-2", canRefresh: true, suggestions: [{ id: "sug-1", label: "Run checks", prompt: "Run the release checks." }] });
    const queryClient = createTestQueryClient();
    renderLiveConversation(queryClient);

    const skeleton = await screen.findByTestId("followup-chips-skeleton");
    const loadingRow = skeleton.closest("[data-followup-row]")!;
    expect(within(loadingRow as HTMLElement).getByText(t("chatFollowUpGroupLabel"))).toBeTruthy();
    expect(loadingRow.className).toContain("border-t");

    pending = false;
    await act(async () => { await queryClient.invalidateQueries(); });
    const group = await screen.findByRole("group", { name: t("chatFollowUpGroupLabel") });
    const row = group.closest("[data-followup-row]")!;
    expect(row.className).toContain("border-t");
    expect(within(row as HTMLElement).getByText(t("chatFollowUpGroupLabel")).compareDocumentPosition(group) & Node.DOCUMENT_POSITION_FOLLOWING)
      .toBeTruthy();
    expect(within(row as HTMLElement).getByRole("button", { name: t("chatFollowUpRefresh") })).toBeTruthy();

    vi.useFakeTimers();
    try {
      const chip = within(group).getByRole("button", { name: t("chatFollowUpSendAria", { label: "Run checks" }) });
      fireEvent.mouseEnter(chip.parentElement!);
      act(() => { vi.advanceTimersByTime(300); });
      expect(screen.queryByRole("group", { name: t("chatFollowUpPreviewHeading") })).toBeNull();
      // Passing over the chip never opens the card.
      fireEvent.mouseLeave(chip.parentElement!);
      act(() => { vi.advanceTimersByTime(600); });
      expect(screen.queryByRole("group", { name: t("chatFollowUpPreviewHeading") })).toBeNull();

      fireEvent.mouseEnter(chip.parentElement!);
      act(() => { vi.advanceTimersByTime(500); });
      expect(screen.getByRole("group", { name: t("chatFollowUpPreviewHeading") })).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not render follow-up chips when the suggestions response is empty", async () => {
    const response = { messageId: "msg-2", canRefresh: false, suggestions: [] };
    const listChatSuggestions = vi.fn().mockResolvedValue(response);
    currentApi.listChatSuggestions = listChatSuggestions;

    const queryClient = createTestQueryClient();
    renderLiveConversation(queryClient);

    await waitFor(() => expect(
      queryClient.getQueryData(workKeys.chatSuggestions("ws-1", "chat-1", "msg-2")),
    ).toEqual(response));
    expect(listChatSuggestions).toHaveBeenCalledWith("chat-1", expect.objectContaining({ workspaceId: "ws-1" }));
    expect(screen.queryByRole("group", { name: t("chatFollowUpGroupLabel") })).toBeNull();
    expect(screen.queryByRole("button", { name: "换一批" })).toBeNull();
  });

  it("shows loading skeleton pills while assist suggestions are pending", async () => {
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      pending: true,
      suggestions: [],
    });
    renderLiveConversation(createTestQueryClient());

    const skeleton = await screen.findByTestId("followup-chips-skeleton");
    expect(skeleton).toBeTruthy();
    expect(skeleton.getAttribute("aria-label")).toBe(t("chatFollowUpLoading"));
  });

  it("Shift+click on a follow-up chip inserts the prompt into the composer without sending", async () => {
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      pending: false,
      suggestions: [
        { id: "sug-1", label: "Add tests", prompt: "Add regression tests for the auth middleware.", primary: true },
      ],
    });
    renderLiveConversation(createTestQueryClient());

    const chipBtn = await screen.findByRole("button", { name: t("chatFollowUpSendAria", { label: "Add tests" }) });
    fireEvent.click(chipBtn, { shiftKey: true });

    expect(currentApi.sendChatMessage).not.toHaveBeenCalled();
    expect(screen.getByLabelText(t("chatComposerLabel"))).toHaveProperty(
      "value",
      "Add regression tests for the auth middleware.",
    );
  });

  it("renders a muted no-response notice for an empty committed assistant message", async () => {
    currentApi.getChat = vi.fn().mockResolvedValue(
      makeChatDetail({
        messages: [
          makeMessage({ id: "msg-1", role: "user", turnSeq: 1, body: "Run quiet check" }),
          makeMessage({ id: "msg-2", role: "assistant", turnSeq: 1, body: "", status: "committed", attachments: [] }),
        ],
      }),
    );
    renderLiveConversation(createTestQueryClient());

    expect(await screen.findByText(t("chatMessageNoResponse"))).toBeTruthy();
  });

  it("shows authored suggestions without an action to replace them", async () => {
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [{ id: "original", label: "Original", prompt: "Original prompt" }],
    });
    renderLiveConversation(createTestQueryClient());

    expect(await screen.findByRole("button", { name: t("chatFollowUpSendAria", { label: "Original" }) })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "换一批" })).toBeNull();
  });

  it("emphasizes the primary suggestion and keeps the current batch when refresh fails", async () => {
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: true,
      suggestions: [
        { id: "regular", label: "Explain validation", prompt: "Explain both validation checks.", primary: false },
        { id: "primary", label: "Add regression tests", prompt: "Help me test the two validation checks.", primary: true },
        { id: "third", label: "Update the checklist", prompt: "Add these checks to my release checklist.", primary: false },
      ],
    });
    const refresh = vi.fn().mockRejectedValue(new Error("provider failed"));
    currentApi.refreshChatSuggestions = refresh;
    renderLiveConversation(createTestQueryClient());
    const primary = await screen.findByRole("button", { name: t("chatFollowUpSendAria", { label: "Add regression tests" }) });
    expect(primary.closest("[data-primary=true]")?.classList.contains("bg-info-surface")).toBe(true);
    const regular = screen.getByRole("button", { name: t("chatFollowUpSendAria", { label: "Explain validation" }) });
    expect(regular.closest("[data-primary=true]")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "换一批" }));
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", "暂时无法生成新的追问，请重试。");
    expect(refresh).toHaveBeenCalledWith("chat-1", "msg-2", { workspaceId: "ws-1" });
    expect(primary.isConnected).toBe(true);
  });

  it("hides follow-up chips while a run is streaming or when latest message is not a completed assistant turn", async () => {
    const listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [{ id: "sug-1", label: "Next step", prompt: "Continue analysis" }],
    });
    currentApi.listChatSuggestions = listChatSuggestions;
    currentApi.getChat = vi.fn().mockResolvedValue(
      makeChatDetail({
        activeRun: {
          id: "run-live",
          status: "running",
          steerable: true,
          createdAt: "2026-12-01T10:01:00.000Z",
        } as unknown as Run,
      }),
    );
    currentApi.listChatRunEvents = vi.fn().mockResolvedValue({ events: [] });

    const queryClient = createTestQueryClient();
    renderLiveConversation(queryClient);

    await screen.findByText("Found two missing auth checks.");
    expect(screen.queryByRole("group", { name: t("chatFollowUpGroupLabel") })).toBeNull();
    expect(listChatSuggestions).not.toHaveBeenCalled();
  });

  it("sends prompt in 1 click, disables all chips while sending, and prevents double-send on rapid clicks", async () => {
    let resolveSend!: (value: unknown) => void;
    const sendChatMessage = vi.fn().mockImplementation(
      () =>
        new Promise(resolve => {
          resolveSend = resolve;
        }),
    );
    currentApi.sendChatMessage = sendChatMessage;
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [
        { id: "sug-1", label: "Run Nuclei check", prompt: "Execute Nuclei template verification now." },
        { id: "sug-2", label: "Export report", prompt: "Export markdown audit summary." },
      ],
    });

    const queryClient = createTestQueryClient();
    renderLiveConversation(queryClient);

    const chip1Btn = await screen.findByRole("button", {
      name: t("chatFollowUpSendAria", { label: "Run Nuclei check" }),
    });
    const chip2Btn = screen.getByRole("button", {
      name: t("chatFollowUpSendAria", { label: "Export report" }),
    });

    // Rapid synchronous double-click before promise settles
    fireEvent.click(chip1Btn);
    fireEvent.click(chip1Btn);
    fireEvent.click(chip2Btn);

    await waitFor(() => {
      expect(sendChatMessage).toHaveBeenCalledTimes(1);
      expect((chip1Btn as HTMLButtonElement).disabled).toBe(true);
      expect((chip2Btn as HTMLButtonElement).disabled).toBe(true);
    });
    expect(sendChatMessage.mock.calls[0]?.[0]).toBe("chat-1");
    expect(sendChatMessage.mock.calls[0]?.[1]).toMatchObject({
      body: "Execute Nuclei template verification now.",
    });

    await act(async () => {
      resolveSend({ message: makeMessage({ id: "msg-3", role: "user", turnSeq: 3 }) });
    });
  });

  it("edits a suggestion from its card: an empty composer takes the prompt, a draft gets it appended, nothing is sent", async () => {
    const sendChatMessage = vi.fn();
    currentApi.sendChatMessage = sendChatMessage;
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [
        { id: "sug-edit", label: "Draft rollout plan", prompt: "Prepare a staged canary rollout plan with rollback metrics." },
        { id: "sug-two", label: "List risks", prompt: "List the rollout risks." },
      ],
    });

    renderLiveConversation(createTestQueryClient());

    const chip = await screen.findByRole("button", { name: t("chatFollowUpSendAria", { label: "Draft rollout plan" }) });
    fireEvent.mouseEnter(chip.parentElement!);
    fireEvent.click(within(await screen.findByRole("group", { name: t("chatFollowUpPreviewHeading") }))
      .getByRole("button", { name: t("chatFollowUpEdit") }));

    const composerTextarea = screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
    expect(composerTextarea.value).toBe("Prepare a staged canary rollout plan with rollback metrics.");
    expect(document.activeElement).toBe(composerTextarea);
    expect(screen.queryByRole("group", { name: t("chatFollowUpPreviewHeading") })).toBeNull();

    fireEvent.change(composerTextarea, { target: { value: "Only the frontend." } });
    const second = screen.getByRole("button", { name: t("chatFollowUpSendAria", { label: "List risks" }) });
    fireEvent.click(second, { shiftKey: true });
    await waitFor(() => expect(composerTextarea.value).toBe("Only the frontend.\n\nList the rollout risks."));
    expect(composerTextarea.selectionStart).toBe(composerTextarea.value.length);
    expect(sendChatMessage).not.toHaveBeenCalled();
  });

  it("sends a suggestion from its card and keeps the card closed while suggestions are disabled", async () => {
    let resolveSend!: (value: unknown) => void;
    const sendChatMessage = vi.fn().mockImplementation(() => new Promise(resolve => { resolveSend = resolve; }));
    currentApi.sendChatMessage = sendChatMessage;
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [
        { id: "sug-1", label: "Run checks", prompt: "Run the release checks." },
        { id: "sug-2", label: "Export report", prompt: "Export the report." },
      ],
    });
    renderLiveConversation(createTestQueryClient());

    const chip = await screen.findByRole("button", { name: t("chatFollowUpSendAria", { label: "Run checks" }) });
    fireEvent.mouseEnter(chip.parentElement!);
    fireEvent.click(within(await screen.findByRole("group", { name: t("chatFollowUpPreviewHeading") }))
      .getByRole("button", { name: t("chatSend") }));
    await waitFor(() => expect(sendChatMessage).toHaveBeenCalledTimes(1));
    expect(sendChatMessage.mock.calls[0]?.[1]).toMatchObject({ body: "Run the release checks." });
    expect(screen.queryByRole("group", { name: t("chatFollowUpPreviewHeading") })).toBeNull();

    const other = screen.getByRole("button", { name: t("chatFollowUpSendAria", { label: "Export report" }) });
    expect((other as HTMLButtonElement).disabled).toBe(true);
    fireEvent.mouseEnter(other.parentElement!);
    // Longer than the hover delay of an enabled chip.
    await act(() => new Promise(resolve => setTimeout(resolve, 600)));
    expect(screen.queryByRole("group", { name: t("chatFollowUpPreviewHeading") })).toBeNull();

    await act(async () => {
      resolveSend({ message: makeMessage({ id: "msg-3", role: "user", turnSeq: 3 }) });
    });
  });

  it("offers only send in the card on a surface without a composer, and Shift-click sends there", async () => {
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [{ id: "sug-1", label: "Run checks", prompt: "Run the release checks." }],
    });
    const onSendPrompt = vi.fn();
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <ChatFollowUpChips workspaceId="ws-1" chatId="chat-1"
          latestMessage={makeMessage({ id: "msg-2", role: "assistant", turnSeq: 2 })}
          onSendPrompt={onSendPrompt} />
      </QueryClientProvider>,
    );

    const chip = await screen.findByRole("button", { name: t("chatFollowUpSendAria", { label: "Run checks" }) });
    fireEvent.mouseEnter(chip.parentElement!);
    const card = await screen.findByRole("group", { name: t("chatFollowUpPreviewHeading") });
    expect(within(card).queryByRole("button", { name: t("chatFollowUpEdit") })).toBeNull();
    expect(within(card).getByRole("button", { name: t("chatSend") })).toBeTruthy();
    fireEvent.click(chip, { shiftKey: true });
    await waitFor(() => expect(onSendPrompt).toHaveBeenCalledWith("Run the release checks."));
  });

  it("shifts a follow-up card back inside the viewport from either edge", () => {
    expect(followUpCardShift(191, 232, 390)).toBe(-41);
    expect(followUpCardShift(-20, 200, 390)).toBe(28);
    expect(followUpCardShift(40, 200, 390)).toBe(0);
    // A card wider than the viewport keeps its start edge visible.
    expect(followUpCardShift(100, 500, 390)).toBe(-92);
  });

  it("keeps the follow-up card of the right-most chip on screen and selects only the prompt on triple-click", async () => {
    currentApi.listChatSuggestions = vi.fn().mockResolvedValue({
      messageId: "msg-2",
      canRefresh: false,
      suggestions: [{ id: "sug-1", label: "Run checks", prompt: "Run the release checks." }],
    });
    const viewport = vi.spyOn(document.documentElement, "clientWidth", "get").mockReturnValue(390);
    const rects = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const left = this.querySelector("[data-followup-chip]") ? 191 : 0;
      const width = this.dataset.followupCard !== undefined ? 232 : 0;
      return { left, width, x: left, y: 0, top: 0, right: left + width, bottom: 0, height: 0, toJSON: () => ({}) };
    });
    try {
      render(
        <QueryClientProvider client={createTestQueryClient()}>
          <ChatFollowUpChips workspaceId="ws-1" chatId="chat-1"
            latestMessage={makeMessage({ id: "msg-2", role: "assistant", turnSeq: 2 })}
            onSendPrompt={vi.fn()} />
        </QueryClientProvider>,
      );
      const chip = await screen.findByRole("button", { name: t("chatFollowUpSendAria", { label: "Run checks" }) });
      fireEvent.mouseEnter(chip.parentElement!);
      const card = await screen.findByRole("group", { name: t("chatFollowUpPreviewHeading") });
      await waitFor(() => expect(card.closest<HTMLElement>("[data-followup-card]")!.style.left).toBe("-41px"));

      const prompt = within(card).getByText("Run the release checks.");
      fireEvent.click(prompt, { detail: 3 });
      expect(String(window.getSelection())).toBe("Run the release checks.");
    } finally {
      viewport.mockRestore();
      rects.mockRestore();
    }
  });

  it("persists per-workspace vocabulary in localStorage and normalizes tokens locally without false positives", () => {
    addWorkspaceVocabularyTerm("ws-alpha", "Baton");
    addWorkspaceVocabularyTerm("ws-alpha", "Worktree");
    addWorkspaceVocabularyTerm("ws-alpha", "Nuclei");
    addWorkspaceVocabularyTerm("ws-beta", "OtherTerm");

    expect(window.localStorage.getItem(voiceVocabularyStorageKey("ws-alpha"))).toBe(
      JSON.stringify(["Baton", "Worktree", "Nuclei"]),
    );
    expect(getWorkspaceVocabulary("ws-beta")).toEqual(["OtherTerm"]);

    const corrected = applyVocabularyCorrections(
      "please click the button in baton work tree to run nuclei and observer ward in pipeline",
      [...getWorkspaceVocabulary("ws-alpha"), "ObserverWard", "Pi"],
    );
    expect(corrected).toBe(
      "please click the button in Baton Worktree to run Nuclei and ObserverWard in pipeline",
    );
  });

  it("handles unsupported browsers gracefully and still opens the workspace vocabulary popover", () => {
    const onTranscript = vi.fn();
    render(<VoiceDictationButton workspaceId="ws-1" onTranscript={onTranscript} />);

    const micBtn = screen.getByRole("button", { name: t("voiceDictationUnsupported") }) as HTMLButtonElement;
    expect(micBtn.disabled).toBe(true);
    expect(micBtn.getAttribute("title")).toBe(t("voiceDictationUnsupported"));

    const vocabBtn = screen.getByRole("button", { name: t("voiceVocabPopoverLabel") });
    fireEvent.click(vocabBtn);

    expect(screen.getByRole("dialog", { name: t("voiceVocabPopoverLabel") })).toBeTruthy();
    expect(screen.getByText(t("voiceVocabEmpty"))).toBeTruthy();
  });

  it("dictates into ChatComposer & CommentEditor with custom vocab correction, IME guard, error handling, and unmount cleanup", async () => {
    (window as SpeechWindowGlobal).webkitSpeechRecognition = MockSpeechRecognition;
    document.documentElement.lang = "en-US";

    const queryClient = createTestQueryClient();
    const { unmount } = renderLiveConversation(queryClient);

    fireEvent.click(await screen.findByRole("button", { name: t("chatComposerAdd") }));
    const startMicBtn = await screen.findByRole("button", { name: t("voiceDictationStart") });

    // Add custom workspace vocabulary via the Vocab popover inside ChatComposer
    const vocabTrigger = screen.getByRole("button", { name: t("voiceVocabPopoverLabel") });
    fireEvent.click(vocabTrigger);

    const vocabInput = screen.getByPlaceholderText(t("voiceVocabInputPlaceholder"));
    fireEvent.change(vocabInput, { target: { value: "Baton" } });
    fireEvent.click(within(screen.getByRole("dialog", { name: t("voiceVocabPopoverLabel") })).getByRole("button", { name: t("voiceVocabAdd") }));

    fireEvent.change(vocabInput, { target: { value: "Worktree" } });
    fireEvent.keyDown(vocabInput, { key: "Enter" });

    expect(getWorkspaceVocabulary("ws-1")).toEqual(["Baton", "Worktree"]);

    // Start live dictation
    fireEvent.click(startMicBtn);
    expect(MockSpeechRecognition.instances).toHaveLength(1);
    const rec1 = MockSpeechRecognition.instances[0]!;
    expect(rec1.lang).toBe("en-US");
    expect(rec1.start).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("voice-recording-indicator")).toBeTruthy();

    // Interim transcript is not committed prematurely
    act(() => {
      rec1.emitInterimTranscript("checking baton");
    });
    const composerTextarea = screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
    expect(composerTextarea.value).toBe("");

    // Final transcript applies both custom vocabulary ("Baton", "Worktree") and cached agent name ("ObserverWard")
    act(() => {
      rec1.emitFinalTranscript("sync baton work tree with observer ward");
    });
    expect(composerTextarea.value).toBe("sync Baton Worktree with ObserverWard");

    // Guard against active IME composition: buffer transcript until compositionEnd
    fireEvent.compositionStart(composerTextarea);
    act(() => {
      rec1.emitFinalTranscript("after baton check");
    });
    expect(composerTextarea.value).toBe("sync Baton Worktree with ObserverWard");

    fireEvent.compositionEnd(composerTextarea);
    expect(composerTextarea.value).toBe("sync Baton Worktree with ObserverWard after Baton check");

    // Simulate permission-denied error ("not-allowed")
    act(() => {
      rec1.emitError("not-allowed");
    });
    expect(screen.queryByTestId("voice-recording-indicator")).toBeNull();
    expect(screen.getByRole("alert").textContent).toBe(t("voiceDictationPermissionDenied"));

    // Start a second session in zh-CN and verify unmount calls recognition.stop()
    document.documentElement.lang = "zh-CN";
    const restartBtn = screen.getByRole("button", { name: t("voiceDictationStart") });
    fireEvent.click(restartBtn);
    expect(MockSpeechRecognition.instances).toHaveLength(2);
    const rec2 = MockSpeechRecognition.instances[1]!;
    expect(rec2.lang).toBe("zh-CN");
    expect(rec2.stop).not.toHaveBeenCalled();

    unmount();
    expect(rec2.stop).toHaveBeenCalledTimes(1);
  });

  it("wires VoiceDictationButton into CommentEditor and handles no-speech error cleanly", () => {
    (window as SpeechWindowGlobal).SpeechRecognition = MockSpeechRecognition;
    addWorkspaceVocabularyTerm("ws-1", "Nuclei");

    const onSubmit = vi.fn().mockResolvedValue(undefined);
    const queryClient = createTestQueryClient();

    render(
      <QueryClientProvider client={queryClient}>
        <CommentEditor
          issueId="iss-1"
          members={[DEFAULT_MEMBER]}
          label="Comment"
          submitLabel="Post"
          pending={false}
          allowUploads={false}
          onSubmit={onSubmit}
        />
      </QueryClientProvider>,
    );

    const micBtn = screen.getByRole("button", { name: t("voiceDictationStart") });
    fireEvent.click(micBtn);

    const rec = MockSpeechRecognition.instances[0]!;
    act(() => {
      rec.emitFinalTranscript("verify nuclei report with alice");
    });

    const commentBox = screen.getByLabelText("Comment") as HTMLTextAreaElement;
    expect(commentBox.value).toBe("verify Nuclei report with Alice");
    expect(onSubmit).not.toHaveBeenCalled();

    // Simulate no-speech error
    act(() => {
      rec.emitError("no-speech");
    });
    expect(screen.getByRole("alert").textContent).toBe(t("voiceDictationNoSpeech"));
  });
});
