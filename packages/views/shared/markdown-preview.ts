/** Current names of mentioned members, agents and squads, keyed by `type/id` with a lower-case id. */
export type MentionNames = ReadonlyMap<string, string>;

const MENTION_URL_RE = /^mention:\/\/([a-z]+)\/([^\s]+)$/u;
const FENCE_LINE_RE = /^\s*(`{3,}|~{3,})([^\n]*)$/u;
const CODE_TOKEN_RE = /\uE000C(\d+)\uE001/gu;
const WORD_OR_UNDERSCORE_RE = /[\p{L}\p{N}_]/u;
const ASCII_ALNUM_OR_STAR_RE = /[A-Za-z0-9*]/u;
const WHITESPACE_CHAR_RE = /\s/u;

/**
 * Extract fenced code blocks (``` or ~~~) in a single O(N) line pass so their inner
 * bodies are protected verbatim from link and emphasis stripping without regex backtracking.
 */
function extractFencedCodeBlocks(input: string, stashCode: (code: string) => string): string {
  if (!input.includes("```") && !input.includes("~~~")) {
    return input;
  }
  const lines = input.split("\n");
  const out: string[] = [];
  let fenceChar = "";
  let fenceLen = 0;
  let codeLines: string[] = [];

  for (const line of lines) {
    const match = FENCE_LINE_RE.exec(line);
    if (fenceChar === "") {
      if (match) {
        const fence = match[1]!;
        fenceChar = fence[0]!;
        fenceLen = fence.length;
        codeLines = [];
        continue;
      }
      out.push(line);
      continue;
    }

    if (match && match[1]![0] === fenceChar && match[1]!.length >= fenceLen && match[2]!.trim().length === 0) {
      out.push(stashCode(codeLines.join("\n")));
      fenceChar = "";
      fenceLen = 0;
      codeLines = [];
      continue;
    }
    codeLines.push(line);
  }

  if (fenceChar !== "") {
    out.push(stashCode(codeLines.join("\n")));
  }
  return out.join("\n");
}

/**
 * Strip balanced inline emphasis delimiters in a single guaranteed O(N) scan
 * (no quadratic backtracking on unmatched delimiters).
 */
function stripBalancedDelimiter(
  text: string,
  delim: string,
  mode: "double-star-tilde" | "underscore" | "single-star",
): string {
  const dlen = delim.length;
  if (text.length < dlen * 2 + 1 || !text.includes(delim)) {
    return text;
  }

  const len = text.length;
  const isOpener = (idx: number): boolean => {
    const after = idx + dlen < len ? text[idx + dlen]! : "";
    if (!after || WHITESPACE_CHAR_RE.test(after)) return false;
    const before = idx > 0 ? text[idx - 1]! : "";
    if (mode === "underscore") {
      return !before || !WORD_OR_UNDERSCORE_RE.test(before);
    }
    if (mode === "single-star") {
      return after !== "*" && (!before || !ASCII_ALNUM_OR_STAR_RE.test(before));
    }
    return true;
  };

  const isCloser = (idx: number): boolean => {
    const before = idx > 0 ? text[idx - 1]! : "";
    if (!before || WHITESPACE_CHAR_RE.test(before)) return false;
    const after = idx + dlen < len ? text[idx + dlen]! : "";
    if (mode === "underscore") {
      return !after || !WORD_OR_UNDERSCORE_RE.test(after);
    }
    if (mode === "single-star") {
      return before !== "*" && (!after || !ASCII_ALNUM_OR_STAR_RE.test(after));
    }
    return true;
  };

  let openPos = -1;
  let emitFrom = 0;
  let parts: string[] | null = null;
  let i = 0;

  while (i <= len - dlen) {
    if (text.startsWith(delim, i)) {
      if (openPos !== -1 && i > openPos + dlen && isCloser(i)) {
        if (!parts) parts = [];
        parts.push(text.slice(emitFrom, openPos));
        parts.push(text.slice(openPos + dlen, i));
        emitFrom = i + dlen;
        openPos = -1;
        i += dlen;
        continue;
      }
      if (openPos === -1 && isOpener(i)) {
        openPos = i;
        i += dlen;
        continue;
      }
      i += dlen;
      continue;
    }
    i += 1;
  }

  if (!parts) return text;
  parts.push(text.slice(emitFrom));
  return parts.join("");
}

/**
 * Replace Markdown links and images — including URLs with balanced parentheses such as
 * Wikipedia links — with their display text, resolving Baton `mention://` targets via `names`.
 * Precomputes bracket and parenthesis matches in O(N) so pathological unclosed syntax stays linear.
 */
function stripMarkdownLinks(input: string, names?: MentionNames): string {
  const len = input.length;
  if (len === 0 || !input.includes("[") || !input.includes("](")) {
    return input;
  }

  const nextCloseBracket = new Int32Array(len).fill(-1);
  let lastBracket = -1;
  for (let k = len - 1; k >= 0; k -= 1) {
    if (input[k] === "]") lastBracket = k;
    nextCloseBracket[k] = lastBracket;
  }

  const matchingParen = new Int32Array(len).fill(-1);
  const parenStack: number[] = [];
  for (let k = 0; k < len; k += 1) {
    const ch = input[k];
    if (ch === "\\") {
      k += 1;
      continue;
    }
    if (ch === "(") {
      parenStack.push(k);
    } else if (ch === ")" && parenStack.length > 0) {
      matchingParen[parenStack.pop()!] = k;
    }
  }

  const parts: string[] = [];
  let emitFrom = 0;
  let i = 0;
  while (i < len) {
    const isImage = input[i] === "!" && input[i + 1] === "[";
    const openBracket = isImage ? i + 1 : input[i] === "[" ? i : -1;
    if (openBracket === -1) {
      i += 1;
      continue;
    }

    const closeBracket = openBracket + 1 < len ? nextCloseBracket[openBracket + 1]! : -1;
    if (closeBracket === -1) {
      break;
    }
    if (input[closeBracket + 1] !== "(") {
      i += 1;
      continue;
    }

    const closeParen = matchingParen[closeBracket + 1]!;
    if (closeParen === -1) {
      i += 1;
      continue;
    }

    const label = input.slice(openBracket + 1, closeBracket);
    const target = input.slice(closeBracket + 2, closeParen).trim();
    parts.push(input.slice(emitFrom, i));
    if (!isImage) {
      const mention = MENTION_URL_RE.exec(target);
      if (mention) {
        const [, type, id] = mention;
        const resolved = type && id ? names?.get(`${type}/${id.toLowerCase()}`) : undefined;
        parts.push(resolved ? `@${resolved}` : label);
      } else {
        parts.push(label);
      }
    } else {
      parts.push(label);
    }
    i = closeParen + 1;
    emitFrom = i;
  }

  if (parts.length === 0) return input;
  parts.push(input.slice(emitFrom));
  return parts.join("");
}

/**
 * Strip common Markdown & Baton mention syntax into clean plain text for compact
 * list previews (Inbox rows, My Reviews cards, RunLogModal summaries, etc.). A mention shows
 * the name it has now when `names` knows it, like rendered comments do, and the written label otherwise.
 * Code blocks and inline code spans are shielded from Markdown emphasis stripping so expressions
 * such as `const x=a*b*c;` remain verbatim, and all passes run in linear O(N) time.
 */
export function stripMarkdownPreview(raw: string, names?: MentionNames): string {
  if (!raw) return "";

  const codeLiterals: string[] = [];
  const stashCode = (code: string): string => {
    const idx = codeLiterals.length;
    codeLiterals.push(code);
    return `\uE000C${idx}\uE001`;
  };

  let text = extractFencedCodeBlocks(raw, stashCode)
    // Preserve inline code span contents verbatim.
    .replace(/`([^`\n]+)`/gu, (_match, code: string) => stashCode(code));

  text = stripMarkdownLinks(text, names)
    // ATX headings (### Title -> Title)
    .replace(/(^|\n)[ \t]{0,3}#{1,6}[ \t]+/gu, "$1")
    // Blockquotes (> quote -> quote)
    .replace(/(^|\n)[ \t]*>[ \t]?/gu, "$1")
    // List bullets (- item / * item) -> · item (run before inline emphasis so leading `* ` is not treated as italics)
    .replace(/(^|\n)[ \t]*[-*+][ \t]+/gu, "$1· ");

  // Iteratively peel nested emphasis markers in O(N) time while leaving snake_case,
  // snake__case__name, and arithmetic expressions like a*b*c intact.
  for (let pass = 0; pass < 3; pass += 1) {
    let next = stripBalancedDelimiter(text, "**", "double-star-tilde");
    next = stripBalancedDelimiter(next, "~~", "double-star-tilde");
    next = stripBalancedDelimiter(next, "__", "underscore");
    next = stripBalancedDelimiter(next, "*", "single-star");
    next = stripBalancedDelimiter(next, "_", "underscore");
    if (next === text) break;
    text = next;
  }

  if (codeLiterals.length > 0) {
    text = text.replace(CODE_TOKEN_RE, (_match, idx: string) => codeLiterals[Number(idx)] ?? "");
  }

  return text.replace(/\s+/gu, " ").trim();
}
