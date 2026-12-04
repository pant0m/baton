import { COMMENT_BODY_MAX_CHARS } from "@baton/core";
import { fireEvent, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { click } from "../test-support";
import { NewComment } from "./comment-thread";

const member = { userId: "12345678-aaaa-4aaa-aaaa-123456789abc", name: "Alice", email: "a@example.test", avatar: "", role: "owner" } as const;

test("the composer refuses a comment over the length limit before sending it", async () => {
  const { writes } = mountSettings(<NewComment issueId="issue" members={[member]} membersReady apiBase="" />, () => failure("unexpected", 500));
  const field = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fireEvent.change(field, { target: { value: "a".repeat(COMMENT_BODY_MAX_CHARS + 1) } });
  click(t("issueSend"));
  expect(await screen.findByText(t("commentBodyTooLong", { limit: COMMENT_BODY_MAX_CHARS, count: COMMENT_BODY_MAX_CHARS + 1 }))).toBeTruthy();
  expect(writes.filter(row => row.method === "POST")).toEqual([]);
});
