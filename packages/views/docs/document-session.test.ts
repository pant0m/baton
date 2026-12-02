import { expect, it, vi } from "vitest";
import { DocumentSession } from "./document-session";

const initial = { revision: 1, title: "Doc", content: "a\n\nanchor\n\nb" };
it("opens clean, debounces for 1500 ms and pauses saves and refreshes during composition", async () => {
  vi.useFakeTimers();
  const save = vi.fn(async () => ({
    ...initial,
    revision: 3,
    content: "A\n\nanchor\n\nB",
  }));
  const state = new DocumentSession(initial, save, () => {});
  await vi.advanceTimersByTimeAsync(2000);
  expect(save).not.toHaveBeenCalled();
  state.compose(true);
  state.remote({ ...initial, revision: 2, content: "a\n\nanchor\n\nB" });
  state.edit({ content: "A\n\nanchor\n\nb" });
  await vi.advanceTimersByTimeAsync(2000);
  expect(save).not.toHaveBeenCalled();
  expect(state.base.revision).toBe(1);
  state.compose(false);
  await vi.advanceTimersByTimeAsync(1499);
  expect(save).not.toHaveBeenCalled();
  expect(state.status).toBe("saving");
  await vi.advanceTimersByTimeAsync(1);
  expect(save).toHaveBeenCalledOnce();
  expect(state.draft.content).toBe("A\n\nanchor\n\nB");
  expect(state.status).toBe("saved");
  state.remote({ ...initial, revision: 4, content: "latest" });
  expect(state.draft.content).toBe("latest");
  vi.useRealTimers();
});
it("keeps edits typed while an acknowledgement is pending and recovers a conflicting draft", async () => {
  vi.useFakeTimers();
  let resolve!: (doc: typeof initial) => void;
  const state = new DocumentSession(
    initial,
    () =>
      new Promise((r) => {
        resolve = r;
      }),
    () => {},
  );
  state.edit({ content: "A\n\nanchor\n\nb" });
  await vi.advanceTimersByTimeAsync(1500);
  state.edit({ content: "AA\n\nanchor\n\nb" });
  resolve({ ...initial, revision: 2, content: "A\n\nanchor\n\nB" });
  await vi.advanceTimersByTimeAsync(0);
  expect(state.draft.content).toBe("AA\n\nanchor\n\nB");
  await vi.advanceTimersByTimeAsync(1500);
  state.edit({ content: "AA\n\nanchor\n\nC" });
  resolve({ ...initial, revision: 3, content: "AA\n\nanchor\n\nD" });
  await vi.advanceTimersByTimeAsync(0);
  expect(state.status).toBe("conflict");
  state.loadLatest();
  expect(state.retained[0]?.content).toBe("AA\n\nanchor\n\nC");
  expect(state.draft.content).toBe("AA\n\nanchor\n\nD");
  vi.useRealTimers();
});

it("flags unanchored adjacent edits as a conflict instead of overwriting typed text", async () => {
  vi.useFakeTimers();
  const base = { revision: 1, title: "Doc", content: "a\n\nb" };
  let resolve!: (doc: typeof base) => void;
  const state = new DocumentSession(
    base,
    () =>
      new Promise((r) => {
        resolve = r;
      }),
    () => {},
  );
  state.edit({ content: "A\n\nb" });
  await vi.advanceTimersByTimeAsync(1500);
  state.edit({ content: "AA\n\nb" });
  resolve({ ...base, revision: 2, content: "A\n\nB" });
  await vi.advanceTimersByTimeAsync(0);
  expect(state.status).toBe("conflict");
  expect(state.draft.content).toBe("AA\n\nb");
  vi.useRealTimers();
});

it("applies a queued remote revision when undo removes the last unsaved edit", () => {
  const session = new DocumentSession(initial, vi.fn(), () => {});
  session.edit({ content: "temporary" });
  session.remote({ ...initial, revision: 2, content: "remote" });
  session.edit({ content: initial.content });
  expect(session.draft.content).toBe("remote");
});

it("keeps the disconnect base when a direct write lands and saves the offline body once", async () => {
  const save = vi.fn(
    async (
      _base: typeof initial,
      draft: { title: string; content: string },
    ) => ({ ...draft, revision: 3 }),
  );
  const session = new DocumentSession(initial, save, () => {});
  session.remote({ ...initial, content: "a\n\nanchor\n\nB", revision: 2 });
  session.recoverBody(initial, "A\n\nanchor\n\nb");
  await session.flush();
  expect(save).toHaveBeenCalledTimes(1);
  expect(session.draft.content).toBe("A\n\nanchor\n\nB");
});

it("retains local Markdown and epoch on rejected or stale_epoch live closes", async () => {
  vi.useFakeTimers();
  const save = vi.fn(async (_base: typeof initial, draft: { title: string; content: string }) => ({
    ...draft,
    revision: 2,
  }));
  const session = new DocumentSession(initial, save, () => {});
  session.recordLiveClose("rejected", "epoch-1", "refused local markdown");
  expect(session.closedLive).toMatchObject({
    reason: "rejected",
    epoch: "epoch-1",
    content: "refused local markdown",
  });
  expect(session.draft.content).toBe("refused local markdown");
  expect(session.canJoinLive).toBe(false);
  await vi.advanceTimersByTimeAsync(5000);
  expect(save).not.toHaveBeenCalled();

  session.edit({ content: "edited after rejection" });
  await vi.advanceTimersByTimeAsync(1500);
  expect(save).toHaveBeenCalledTimes(1);
  expect(session.canJoinLive).toBe(true);

  session.recordLiveClose("stale_epoch", "epoch-2", "stale local markdown");
  expect(session.closedLive).toMatchObject({
    reason: "stale_epoch",
    epoch: "epoch-2",
    content: "stale local markdown",
  });
  session.dismissLiveClose();
  expect(session.closedLive).toBeUndefined();
  vi.useRealTimers();
});
