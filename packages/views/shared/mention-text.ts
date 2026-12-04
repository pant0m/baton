import { useMemo } from "react";
import { formatMentionMarkdown, type MentionEntityType, type UnifiedMentionOption } from "./unified-composer-popover";

/**
 * Composers store mentions as `[@Name](mention://type/id)` but show them as `@Name`.
 * These helpers convert between the two so the stored markdown stays the source of truth.
 */
export interface MentionRef { type: MentionEntityType; id: string }
export type MentionRegistry = ReadonlyMap<string, MentionRef>;

const mentionLink = /\[@?((?:\\.|[^\]\\\r\n])+)\]\(mention:\/\/(agent|squad|member|issue|project|workflow|doc|all)\/([0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}|all)\)/gu;
const asciiWord = /[A-Za-z0-9_]/u;

export function issueMentionIds(markdown: string): string[] {
  return Array.from(markdown.matchAll(mentionLink)).flatMap(([, , type, id]) =>
    type === "issue" && id && id !== "all" ? [id.toLowerCase()] : []);
}

/** A document link stores no title; composers pass the titles they know so the link can be shown by one. */
export type DocTitles = ReadonlyMap<string, string>;

const sameRef = (a: MentionRef | undefined, b: MentionRef) => a?.type === b.type && a.id === b.id;
/** A name that can stand for a link in the input: one line with no space at either end. */
const standsAlone = (label: string) => label.trim() === label && label !== "" && !/[\r\n]/u.test(label);
const linkFor = (label: string, ref: MentionRef) => formatMentionMarkdown({ ...ref, name: label }).trimEnd();

/** Find complete registered names, preferring the longest match. */
export function mentionRanges(text: string, mentions: MentionRegistry) {
  const ranges: { start: number; end: number }[] = [];
  if (mentions.size === 0 || !text.includes("@")) return ranges;
  const labels = [...mentions.keys()].sort((a, b) => b.length - a.length);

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
    const end = at + 1 + label.length;
    ranges.push({ start: at, end });
    at = end - 1;
  }
  return ranges;
}

export function expandMentions(text: string, mentions: MentionRegistry): string {
  let from = 0;
  let out = "";
  for (const { start, end } of mentionRanges(text, mentions)) {
    const label = text.slice(start + 1, end);
    out += text.slice(from, start) + linkFor(label, mentions.get(label)!);
    from = end;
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
    if ((type === "all") !== (id === "all")) return whole;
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
  const plain = standsAlone(label) && (!known || sameRef(known, ref));
  if (!plain) return formatMentionMarkdown(option);
  mentions.set(label, ref);
  return `@${label} `;
}

export interface TrackedMention { start: number; end: number; link: string }
export interface EditingText { text: string; ranges: TrackedMention[] }

export function parseMentionText(markdown: string, docTitles?: DocTitles): EditingText {
  const ranges: TrackedMention[] = [];
  const registry = new Map<string, MentionRef>();
  let removed = 0;
  const text = markdown.replace(mentionLink, (whole, escaped: string, type: MentionEntityType, id: string, offset: number) => {
    const title = type === "doc" ? docTitles?.get(id) : undefined;
    const label = title !== undefined && standsAlone(title) ? title : escaped.replace(/\\(.)/gu, "$1");
    const ref = { type, id };
    const known = registry.get(label);
    if ((known && !sameRef(known, ref)) || linkFor(label, ref) !== whole) return whole;
    registry.set(label, ref);
    const start = offset - removed;
    const end = start + 1 + label.length;
    ranges.push({ start, end, link: whole });
    removed += whole.length - (end - start);
    return `@${label}`;
  });
  return { text, ranges };
}

type Suggestion = Pick<UnifiedMentionOption, "type" | "id" | "name" | "insertLabel">;

/** Preserve links wholly outside the replaced text. A selected suggestion supplies its own link. */
export function editMentionText(previous: EditingText, text: string, caret?: number,
  picked?: { start: number; end: number; option: Suggestion }): EditingText {
  const delta = text.length - previous.text.length;
  let start = 0;
  let end = previous.text.length;
  if (picked) {
    start = picked.start;
    end = picked.end;
  } else {
    // Use the post-edit caret to disambiguate identical text on either side of the edit.
    while (caret !== undefined && end > 0 && end + delta > caret &&
      previous.text[end - 1] === text[end + delta - 1]) end--;
    const limit = Math.min(caret ?? text.length, end, end + delta);
    while (start < limit && previous.text[start] === text[start]) start++;
    while (end > start && end + delta > start && previous.text[end - 1] === text[end + delta - 1]) end--;
  }
  const ranges: TrackedMention[] = [];
  for (const range of previous.ranges) {
    if (range.end <= start) ranges.push(range);
    else if (range.start >= end) ranges.push({ ...range, start: range.start + delta, end: range.end + delta });
  }
  if (picked) {
    const label = picked.option.insertLabel ?? picked.option.name;
    if (text.slice(start, end + delta) === `@${label} `) {
      ranges.push({ start, end: start + label.length + 1, link: formatMentionMarkdown(picked.option).trimEnd() });
      ranges.sort((a, b) => a.start - b.start);
    }
  }
  return { text, ranges: ranges.filter(range => {
    const before = text[range.start - 1] ?? "";
    return before !== "[" && !asciiWord.test(before) &&
      !(asciiWord.test(text[range.end - 1] ?? "") && asciiWord.test(text[range.end] ?? ""));
  }) };
}

export function serializeMentionText({ text, ranges }: EditingText): string {
  let from = 0;
  let markdown = "";
  for (const range of ranges) {
    markdown += text.slice(from, range.start) + range.link;
    from = range.end;
  }
  return markdown + text.slice(from);
}

/** Maps a text offset between two parses of the same markdown (e.g. after document titles load). */
export function remapMentionOffset(from: EditingText, to: EditingText, offset: number): number {
  const clamped = Math.max(0, Math.min(offset, from.text.length));
  let markdownOffset = clamped;
  let added = 0;
  for (const range of from.ranges) {
    if (clamped <= range.start) {
      markdownOffset = clamped + added;
      break;
    }
    if (clamped < range.end) {
      markdownOffset = range.start + added + range.link.length;
      break;
    }
    added += range.link.length - (range.end - range.start);
    markdownOffset = clamped + added;
  }

  let removed = 0;
  for (const range of to.ranges) {
    const mdStart = range.start + removed;
    const mdEnd = mdStart + range.link.length;
    if (markdownOffset <= mdStart) return markdownOffset - removed;
    if (markdownOffset < mdEnd) return range.end;
    removed += range.link.length - (range.end - range.start);
  }
  return markdownOffset - removed;
}

export function useMentionText(markdown: string, setMarkdown: (next: string) => void, docTitles?: DocTitles) {
  const parsed = useMemo(() => parseMentionText(markdown, docTitles), [markdown, docTitles]);
  return {
    ...parsed,
    setText: (text: string, caret?: number, picked?: { start: number; end: number; option: Suggestion }) =>
      setMarkdown(serializeMentionText(editMentionText(parsed, text, caret, picked))),
    insertionFor: (option: Suggestion) => {
      const mentions = collapseMentions(markdown).mentions;
      // Titles already standing for a document are taken, so a second document with the same title is written out.
      for (const range of parsed.ranges) {
        const id = /\(mention:\/\/doc\/([^)]+)\)$/u.exec(range.link)?.[1];
        if (id) mentions.set(parsed.text.slice(range.start + 1, range.end), { type: "doc", id });
      }
      return mentionInsertion(option, mentions);
    },
  };
}
