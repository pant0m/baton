import type { ChatMessage } from "@baton/core";
import { describe, expect, it } from "vitest";
import { transcriptMessages } from "./chat-transcript";

function message(id: string, overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id, chatId: "chat-1", turnSeq: 1, role: "user", authorType: "member", authorId: "alice", body: id, attachments: [],
    runId: null, wakeupId: null, steeredRunId: null, status: "committed", createdAt: "2026-11-27T01:00:00Z", updatedAt: "2026-11-27T01:00:00Z",
    ...overrides,
  };
}

describe("transcriptMessages", () => {
  const live = message("live", { turnSeq: 1, runId: "run-live" });
  const steer = message("steer", { turnSeq: 2, steeredRunId: "run-live" });
  const queued = message("queued", { turnSeq: 3, runId: "run-q1" });
  const wakeup = message("wakeup", { turnSeq: 4, runId: "run-q2", wakeupId: "wakeup-1", authorType: "autopilot" });

  it("leaves a message waiting in the queue to the queued bar", () => {
    expect(transcriptMessages([live, steer, queued, wakeup], [{ id: "run-q1" }, { id: "run-q2" }]).map(item => item.id))
      .toEqual(["live", "steer"]);
  });

  it("shows a message once its run has left the queue", () => {
    const reply = message("reply", { turnSeq: 1, role: "assistant", authorType: "agent", runId: "run-live" });
    expect(transcriptMessages([live, reply, queued], []).map(item => item.id)).toEqual(["live", "reply", "queued"]);
  });

  it("keeps the transcript whole when the server leaves queued messages out", () => {
    expect(transcriptMessages([live, steer], [{ id: "run-q1" }]).map(item => item.id)).toEqual(["live", "steer"]);
  });
});
