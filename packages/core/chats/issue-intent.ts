/**
 * Detects when a chat message asks for an issue to be created, and drafts the issue from it. Messages are
 * matched in Chinese, the product language: "帮我建一个任务", "把上面的内容转成工单", "新建一条待办".
 */
const createRequest =
  /^(?:请(?:你)?|麻烦(?:你)?|帮我|请帮我)?\s*(?:(?:把|将|用)[^\n]{1,240}?(?:(?:建(?:立)?|创(?:建|立)|转)(?:成|为)?)|(?:新建|创建|建立|建个|建一条|建一个))\s*(?:一[条个项份]|个)?(?:Baton\s*)?(?:本地|工作区)?(?:的)?(?:任务|待办|工单)/iu;
/** "The message above", "the previous one", "just now": the request refers to the previous message. */
const previousReference = /(?:上(?:一条|面|述)|刚才)/u;
const quoted = /[「『“"]([^」』”"\n]+)[」』”"]/u;

export const CHAT_ISSUE_TITLE_LIMIT = 160;

export type ChatIssueIntentMessage = { role: string; body: string };

export type ChatIssueIntent = {
  /** Whether the message explicitly asks for an issue, so the action is suggested rather than offered. */
  requested: boolean;
  title: string;
  description: string;
};

export function isChatIssueRequest(message: ChatIssueIntentMessage): boolean {
  return message.role === "user" && createRequest.test(message.body.trim());
}

/**
 * Drafts the issue for a chat message. A request that refers to the previous message drafts from that message;
 * a quoted phrase in a request becomes the title; otherwise the title is the first line of the content.
 */
export function chatIssueIntent(message: ChatIssueIntentMessage, previous?: ChatIssueIntentMessage): ChatIssueIntent {
  const requested = isChatIssueRequest(message);
  const description = requested && previous && previousReference.test(message.body) ? previous.body : message.body;
  const quotedTitle = requested ? quoted.exec(message.body)?.[1] : undefined;
  const title = (quotedTitle ?? description.trim().split(/\r?\n/u)[0] ?? "").slice(0, CHAT_ISSUE_TITLE_LIMIT);
  return { requested, title, description };
}
