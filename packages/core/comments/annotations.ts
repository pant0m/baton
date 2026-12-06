export const QUICK_REACTION_EMOJIS = ["👍", "🎉", "❤️", "🚀", "👀"] as const;

export interface StagedCommentAnnotation {
  id: string;
  commentId: string;
  authorLabel?: string;
  quote: string;
  note: string;
}

export interface ConsolidatedMentionActor {
  type: "member" | "agent" | "squad";
  id: string;
  name: string;
}

/**
 * Escapes canonical `[...](mention://...)` links, raw `mention://` URIs, and `@` markers inside
 * quoted comment text so quoted passages never spoof actor mentions or trigger unintended agent runs.
 */
export function escapeQuotedMentions(quote: string): string {
  return quote
    .replace(/\[@([^\]]*)\]\(\s*mention:\/\/[^)]*\)/giu, (_match, label: string) => `@${label}`)
    .replace(/mention:\/\//giu, "mention\\://")
    .replace(/(?<!\\)@/gu, "\\@");
}

/** Turns a passage into a Markdown blockquote whose mentions stay inert. */
export function formatMarkdownQuote(quote: string): string {
  const trimmed = quote.trim();
  if (!trimmed) return "";
  return escapeQuotedMentions(trimmed)
    .split(/\r?\n/u)
    .map(line => `> ${line}`)
    .join("\n");
}

function escapeMentionLabel(name: string): string {
  return name.replace(/[\\[\]`]/gu, "\\$&");
}

export function formatCanonicalActorMention(actor: ConsolidatedMentionActor): string {
  return `[@${escapeMentionLabel(actor.name)}](mention://${actor.type}/${actor.id})`;
}

/**
 * Formats staged `{ quote, note }` annotations into a single structured Markdown reply.
 * Quotes are escaped against mention spoofing, while an optional explicit `@Agent` mention can be
 * prepended outside the blockquotes to trigger a consolidated revision run.
 */
export function formatConsolidatedAnnotations(
  items: readonly Pick<StagedCommentAnnotation, "quote" | "note">[],
  options?: {
    mentionActor?: ConsolidatedMentionActor | null;
    summaryNote?: string;
  },
): string {
  const sections: string[] = [];
  const headerParts: string[] = [];
  if (options?.mentionActor) {
    headerParts.push(formatCanonicalActorMention(options.mentionActor));
  }
  const summary = options?.summaryNote?.trim();
  if (summary) {
    headerParts.push(summary);
  }
  if (headerParts.length > 0) {
    sections.push(headerParts.join(" "));
  }

  for (const item of items) {
    const rawQuote = item.quote.trim();
    const rawNote = item.note.trim();
    if (!rawQuote && !rawNote) continue;
    const blockParts: string[] = [];
    if (rawQuote) {
      blockParts.push(formatMarkdownQuote(rawQuote));
    }
    if (rawNote) {
      blockParts.push(rawNote);
    }
    sections.push(blockParts.join("\n\n"));
  }

  return sections.join("\n\n---\n\n");
}
