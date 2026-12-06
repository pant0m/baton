/** Current names of mentioned members, agents and squads, keyed by `type/id` with a lower-case id. */
export type MentionNames = ReadonlyMap<string, string>;

/**
 * Strip common Markdown & Baton mention syntax into clean plain text for compact
 * list previews (Inbox rows, My Reviews cards, etc.). A mention shows the name it has
 * now when `names` knows it, like rendered comments do, and the written label otherwise.
 */
export function stripMarkdownPreview(raw: string, names?: MentionNames): string {
  if (!raw) return "";
  return raw
    // Baton mentions: [@Alice](mention://member/...) -> @Alice
    .replace(/\[([^\]]+)\]\(mention:\/\/([a-z]+)\/([^)\s]+)\)/gu, (_, label: string, type: string, id: string) => {
      const name = names?.get(`${type}/${id.toLowerCase()}`);
      return name ? `@${name}` : label;
    })
    // Images: ![alt](url) -> alt
    .replace(/!\[([^\]]*)\]\([^)]+\)/gu, "$1")
    // Links: [label](url) -> label
    .replace(/\[([^\]]+)\]\([^)]+\)/gu, "$1")
    // Fenced code markers ```lang
    .replace(/```[^\n]*\n?/gu, "")
    // Inline code backticks
    .replace(/`([^`]+)`/gu, "$1")
    // ATX headings (### Title -> Title)
    .replace(/(^|\n)\s{0,3}#{1,6}\s+/gu, "$1")
    // Blockquotes (> quote -> quote)
    .replace(/(^|\n)\s*>\s?/gu, "$1")
    // Bold / italic / strikethrough markers
    .replace(/(\*\*|__|~~)(.*?)\1/gu, "$2")
    // List bullets (- item / * item) -> · item (or clean space)
    .replace(/(^|\n)\s*[-*+]\s+/gu, "$1· ")
    // Collapse newlines and redundant whitespace cleanly
    .replace(/\s*\n\s*/gu, " ")
    .replace(/\s{2,}/gu, " ")
    .trim();
}
