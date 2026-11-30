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

test("extracts Markdown heading and strips draft prefixes over conversational intro lines", () => {
  const body = [
    "收到，@liutao 确认按**全链路附件/图片上传** + **下发任务头像全量补齐（C）**推进。",
    "",
    "---",
    "",
    "# 任务草案：全链路附件/图片上传支持与下发任务头像全量补齐",
    "",
    "## 背景",
    "补齐图片上传和头像展示。",
  ].join("\n");
  expect(chatIssueIntent({ role: "assistant", body })).toEqual({
    requested: false,
    title: "全链路附件/图片上传支持与下发任务头像全量补齐",
    description: body,
  });
});

test("supports H2 draft headings and strips English/Chinese draft prefixes", () => {
  expect(chatIssueIntent({
    role: "assistant",
    body: "好的，以下为具体方案：\n\n## 方案草案：统一运行日志流订阅\n\n细节如下",
  }).title).toBe("统一运行日志流订阅");

  expect(chatIssueIntent({
    role: "assistant",
    body: "已整理：\n\n## 需求草案: 支持附件预览",
  }).title).toBe("支持附件预览");

  expect(chatIssueIntent({
    role: "assistant",
    body: "# Draft: Live run activity stream",
  }).title).toBe("Live run activity stream");
});

test("cleans inline Markdown formatting and mention links on fallback first line", () => {
  const body = "收到，[@liutao](mention://member/u-1) 确认按**全链路附件/图片上传** + __头像补齐__ 与 `upload.ts` 推进，参考 [设计文档](https://example.test/spec)。";
  expect(chatIssueIntent({ role: "assistant", body }).title).toBe(
    "收到，@liutao 确认按全链路附件/图片上传 + 头像补齐 与 upload.ts 推进，参考 设计文档。",
  );
});

test("ignores hash comments inside fenced code blocks when searching for headings", () => {
  const body = [
    "修复 `run_started` 状态更新异常",
    "",
    "```bash",
    "# run tests locally",
    "pnpm test",
    "```",
  ].join("\n");
  expect(chatIssueIntent({ role: "assistant", body }).title).toBe("修复 run_started 状态更新异常");
});
