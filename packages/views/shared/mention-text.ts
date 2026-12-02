import { useCallback, useMemo, useRef } from "react";
import { formatMentionMarkdown, type MentionEntityType, type UnifiedMentionOption } from "./unified-composer-popover";

/**
 * Composers store mentions as `[@Name](mention://type/id)` but show them as `@Name`.
 * These helpers convert between the two so the stored markdown stays the source of truth.
 */
export interface MentionRef { type: MentionEntityType; id: string }
export type MentionRegistry = ReadonlyMap<string, MentionRef>;

const mentionLink = /\[@((?:\\.|[^\]\\\r\n])+)\]\(mention:\/\/(agent|squad|member|issue|project|workflow)\/([0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})\)/gu;
const asciiWord = /[A-Za-z0-9_]/u;

const sameRef = (a: MentionRef | undefined, b: MentionRef) => a?.type === b.type && a.id === b.id;
const linkFor = (label: string, ref: MentionRef) => formatMentionMarkdown({ ...ref, name: label }).trimEnd();

/** Replaces `@Name` with its mention link wherever a known name stands as its own word. */
export function expandMentions(text: string, mentions: MentionRegistry): string {
  if (mentions.size === 0 || !text.includes("@")) return text;
  const labels = [...mentions.keys()].sort((a, b) => b.length - a.length);
  let out = "";
  let from = 0;
  for (let at = text.indexOf("@"); at !== -1; at = text.indexOf("@", at + 1)) {
    const before = text[at - 1] ?? "";
    // `[@` is a link that is already written out; a letter or digit before `@` reads as an address.
    if (before === "[" || asciiWord.test(before)) continue;
    const label = labels.find(candidate => {
      if (!text.startsWith(candidate, at + 1)) return false;
      const after = text[at + 1 + candidate.length] ?? "";
      return !(asciiWord.test(candidate.at(-1) ?? "") && asciiWord.test(after));
    });
    if (label === undefined) continue;
    out += text.slice(from, at) + linkFor(label, mentions.get(label)!);
    from = at + 1 + label.length;
    at = from - 1;
  }
  return out + text.slice(from);
}

/**
 * Shows mention links by name. A link stays as written when its name already belongs to another target,
 * and nothing is collapsed if the result would not expand back to exactly the same markdown.
 */
export function collapseMentions(markdown: string): { text: string; mentions: Map<string, MentionRef> } {
  const mentions = new Map<string, MentionRef>();
  if (!markdown.includes("](mention://")) return { text: markdown, mentions };
  const text = markdown.replace(mentionLink, (whole, escaped: string, type: MentionEntityType, id: string) => {
    const label = escaped.replace(/\\(.)/gu, "$1");
    const ref = { type, id };
    const known = mentions.get(label);
    if (known && !sameRef(known, ref)) return whole;
    if (linkFor(label, ref) !== whole) return whole;
    mentions.set(label, ref);
    return `@${label}`;
  });
  if (expandMentions(text, mentions) !== markdown) return { text: markdown, mentions: new Map() };
  return { text, mentions };
}

/**
 * Text to insert for a chosen suggestion: `@Name ` when the name can stand for it, otherwise the full link.
 * Records the name in `mentions` so it expands on the way out.
 */
export function mentionInsertion(
  option: Pick<UnifiedMentionOption, "type" | "id" | "name" | "insertLabel">,
  mentions: Map<string, MentionRef>,
): string {
  const label = option.insertLabel ?? option.name;
  const ref = { type: option.type, id: option.id };
  const known = mentions.get(label);
  const plain = label.trim() === label && label !== "" && !/[\r\n]/u.test(label) && (!known || sameRef(known, ref));
  if (!plain) return formatMentionMarkdown(option);
  mentions.set(label, ref);
  return `@${label} `;
}

/**
 * Editing view over a markdown draft: `text` is what the input shows, `setText` stores the markdown for it.
 * Names chosen from suggestions are remembered until `forget()` so they link as soon as they are inserted.
 */
export function useMentionText(markdown: string, setMarkdown: (next: string) => void) {
  const chosen = useRef(new Map<string, MentionRef>());
  const parsed = useMemo(() => collapseMentions(markdown), [markdown]);
  const known = () => new Map([...chosen.current, ...parsed.mentions]);
  const forget = useCallback(() => chosen.current.clear(), []);
  return {
    text: parsed.text,
    toMarkdown: (text: string) => expandMentions(text, known()),
    setText: (text: string) => setMarkdown(expandMentions(text, known())),
    insertionFor: (option: Pick<UnifiedMentionOption, "type" | "id" | "name" | "insertLabel">) => {
      const registry = known();
      const insertion = mentionInsertion(option, registry);
      const label = option.insertLabel ?? option.name;
      if (insertion === `@${label} `) chosen.current.set(label, { type: option.type, id: option.id });
      return insertion;
    },
    forget,
  };
}
