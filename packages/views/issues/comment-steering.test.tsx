import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { CommentSchema } from "@baton/core/comments";
import { CommentSteering } from "./comment-steering";

afterEach(cleanup);

test("shows steering only for the recorded recipients and read only after acknowledgement", () => {
  const now = "2026-12-03T04:00:00Z";
  const input = {
    id: "comment", issue_id: "issue", root_id: null, reply_to_id: null,
    author: { type: "agent", id: "chief" }, body: "Also include 开业", is_note: false,
    mentions: [], revision: 1, deleted: false, created_at: now, updated_at: now,
  };
  const recorded = { agent_id: "writer", agent_name: "文案助手", delivered_at: null };
  const { rerender, container } = render(<CommentSteering steering={CommentSchema.parse(input).steering} />);
  expect(container.textContent).toBe("");

  rerender(<CommentSteering steering={CommentSchema.parse({ ...input, steering: [recorded] }).steering} />);
  expect(screen.getByText("插话给 文案助手")).toBeTruthy();
  expect(screen.queryByText("文案助手 已读取")).toBeNull();

  rerender(<CommentSteering steering={CommentSchema.parse({ ...input, steering: [{ ...recorded, delivered_at: now }] }).steering} />);
  expect(screen.getByText("插话给 文案助手")).toBeTruthy();
  expect(screen.getByText("文案助手 已读取")).toBeTruthy();
});
