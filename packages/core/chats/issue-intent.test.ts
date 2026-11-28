import { expect, test } from "vitest";
import { CHAT_ISSUE_TITLE_LIMIT, chatIssueIntent, isChatIssueRequest } from "./issue-intent";

const user = (body: string) => ({ role: "user", body });

test.each([
  "帮我建一个任务：整理发布清单",
  "请你新建一条待办",
  "麻烦创建工单",
  "把上面的内容转成任务",
  "将这段对话创建为 Baton 工作区的任务",
  "  建个任务  ",
])("detects the issue request %j", body => {
  expect(isChatIssueRequest(user(body))).toBe(true);
});

test.each(["今天的任务是什么？", "任务已经建好了", "帮我看看这个错误", ""])("ignores %j", body => {
  expect(isChatIssueRequest(user(body))).toBe(false);
});

test("only user messages request issues", () => {
  expect(isChatIssueRequest({ role: "assistant", body: "帮我建一个任务" })).toBe(false);
});

test("drafts unrequested messages from their own first line", () => {
  expect(chatIssueIntent({ role: "assistant", body: "  发布说明\n第二行" })).toEqual({
    requested: false, title: "发布说明", description: "  发布说明\n第二行",
  });
});

test("a quoted phrase in a request becomes the title", () => {
  expect(chatIssueIntent(user("帮我建一个任务「修复登录超时」"))).toMatchObject({
    requested: true, title: "修复登录超时", description: "帮我建一个任务「修复登录超时」",
  });
  expect(chatIssueIntent(user('新建任务 "Ship docs"')).title).toBe("Ship docs");
});

test("a request that refers to the previous message drafts from that message", () => {
  const previous = { role: "assistant", body: "计划：\n1. 写测试" };
  expect(chatIssueIntent(user("把上面的内容转成任务"), previous)).toEqual({
    requested: true, title: "计划：", description: previous.body,
  });
  expect(chatIssueIntent(user("帮我建一个任务"), previous).description).toBe("帮我建一个任务");
  expect(chatIssueIntent(user("今天刚才说的"), previous).description).toBe("今天刚才说的");
});

test("titles are limited", () => {
  const body = "a".repeat(CHAT_ISSUE_TITLE_LIMIT + 20);
  expect(chatIssueIntent(user(body)).title).toHaveLength(CHAT_ISSUE_TITLE_LIMIT);
});
