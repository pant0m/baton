/**
 * Detects when a chat message asks for an issue to be created, and drafts the issue from it. Messages are
 * matched in Chinese, the product language: "帮我建一个任务", "把上面的内容转成工单", "新建一条待办".
 */
const createRequest =
  /^(?:请(?:你)?|麻烦(?:你)?|帮我|请帮我)?\s*(?:(?:把|将|用)[^\n]{1,240}?(?:(?:建(?:立)?|创(?:建|立)|转)(?:成|为)?)|(?:新建|创建|建立|建个|建一条|建一个))\s*(?:一[条个项份]|个)?(?:Baton\s*)?(?:本地|工作区)?(?:的)?(?:任务|待办|工单)/iu;
/** "The message above", "the previous one", "just now": the request refers to the previous message. */
const previousReference = /(?:上(?:一条|面|述)|刚才)/u;
const quoted = /[「『“"]([^」』”"\n]+)[」』”"]/u;
const fenceBoundary = /^\s*(?:```|~~~)/u;
const horizontalRule = /^\s*(?:[-*_]\s*){3,}$/u;
const h1Heading = /^\s*#\s+(.+)$/u;
const h2Heading = /^\s*##\s+(.+)$/u;
const anyHeading = /^\s*#{1,6}\s+(.+)$/u;
const draftHeadingPrefix = /^(?:(?:任务|需求|方案|工单|待办)草案|(?:(?:task|issue)\s+)?draft)\s*[:：\-—]\s*/iu;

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

function stripInlineMarkdown(value: string): string {
  return value
    // Images, links, and mention links: `[@name](mention://...)` or `[label](url)` -> `label`.
    .replace(/!?\[([^\]]*)\]\([^)\n]+\)/gu, "$1")
    // Inline code spans: `` `code` `` -> `code`.
    .replace(/`([^`\n]+)`/gu, "$1")
    // Bold (`**text**` / `__text__`) and strikethrough (`~~text~~`).
    .replace(/\*\*([^*\n]+?)\*\*/gu, "$1")
    .replace(/(?<![A-Za-z0-9_])__([^_\n]+?)__(?![A-Za-z0-9_])/gu, "$1")
    .replace(/~~([^~\n]+?)~~/gu, "$1")
    // Italic (`*text*`), avoiding stray asterisks.
    .replace(/(?<!\*)\*([^*\s](?:[^*\n]*?[^*\s])?)\*(?!\*)/gu, "$1")
    .replace(/[ \t]+/gu, " ")
    .trim();
}

function cleanHeading(raw: string): string {
  const withoutClosingHashes = raw.replace(/\s+#+\s*$/u, "");
  const cleaned = stripInlineMarkdown(withoutClosingHashes);
  const stripped = cleaned.replace(draftHeadingPrefix, "").trim();
  return stripped || cleaned;
}

function deriveTitleFromContent(content: string): string {
  const lines = content.split(/\r?\n/u);
  let inFence = false;
  let firstH1 = "";
  let firstH2 = "";
  let firstLine = "";

  for (const line of lines) {
    if (fenceBoundary.test(line)) {
      inFence = !inFence;
      continue;
    }
    if (inFence) continue;
    const trimmed = line.trim();
    if (!trimmed) continue;

    if (!firstLine && !horizontalRule.test(trimmed)) {
      const headingMatch = anyHeading.exec(line);
      firstLine = headingMatch?.[1] ? cleanHeading(headingMatch[1]) : stripInlineMarkdown(trimmed);
    }
    if (!firstH1) {
      const match = h1Heading.exec(line);
      if (match?.[1]) firstH1 = cleanHeading(match[1]);
    }
    if (!firstH2) {
      const match = h2Heading.exec(line);
      if (match?.[1]) firstH2 = cleanHeading(match[1]);
    }
  }

  return firstH1 || firstH2 || firstLine;
}

/**
 * Drafts the issue for a chat message. A request that refers to the previous message drafts from that message;
 * a quoted phrase in a request becomes the title; otherwise prefers a Markdown H1/H2 heading or the cleaned
 * first non-empty line of the content.
 */
export function chatIssueIntent(message: ChatIssueIntentMessage, previous?: ChatIssueIntentMessage): ChatIssueIntent {
  const requested = isChatIssueRequest(message);
  const description = requested && previous && previousReference.test(message.body) ? previous.body : message.body;
  const rawQuoted = requested ? quoted.exec(message.body)?.[1] : undefined;
  const quotedTitle = rawQuoted ? stripInlineMarkdown(rawQuoted) : "";
  const rawTitle = quotedTitle || deriveTitleFromContent(description);
  const title = rawTitle.slice(0, CHAT_ISSUE_TITLE_LIMIT);
  return { requested, title, description };
}
