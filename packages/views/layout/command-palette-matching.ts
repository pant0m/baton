export type SearchScope = "all" | "commands" | "issues" | "people";

const SCOPE_PREFIXES: Readonly<Record<string, SearchScope>> = {
  ">": "commands",
  "#": "issues",
  "@": "people",
};

/** Splits a leading >, # or @ scope prefix from the command-palette query. */
export function parseSearchScope(raw: string): { scope: SearchScope; text: string } {
  const trimmedStart = raw.trimStart();
  const first = trimmedStart[0];
  if (first && Object.hasOwn(SCOPE_PREFIXES, first)) {
    return { scope: SCOPE_PREFIXES[first]!, text: trimmedStart.slice(1).trim() };
  }
  return { scope: "all", text: raw.trim() };
}

/**
 * Full workspace issue identifiers (for example "ACM-42") hit an indexed
 * lookup on the server, so the palette skips debounce for them while keeping
 * debounce for partial prefixes like "ACM-".
 */
export function isExactWorkspaceIdentifier(query: string, prefix: string | undefined): boolean {
  if (!prefix) return false;
  const trimmed = query.trim();
  const head = `${prefix}-`;
  if (trimmed.length <= head.length) return false;
  if (trimmed.slice(0, head.length).toUpperCase() !== head.toUpperCase()) return false;
  const digits = trimmed.slice(head.length);
  return /^\d{1,9}$/u.test(digits) && Number(digits) > 0;
}

function isWordStart(haystack: string, index: number): boolean {
  if (index === 0) return true;
  const prev = haystack[index - 1] ?? "";
  return /[\s\-_/:.()[\]]/u.test(prev);
}

/** Scores how closely `text` matches `query` (exact > prefix > word boundary > substring > multi-term). */
export function scoreText(text: string, query: string): number {
  const cleanQuery = query.trim().toLocaleLowerCase();
  if (!cleanQuery) return 0;
  const lower = text.toLocaleLowerCase();
  if (!lower) return 0;

  if (lower === cleanQuery) return 100;
  if (lower.startsWith(cleanQuery)) return 80;

  const directIndex = lower.indexOf(cleanQuery);
  if (directIndex >= 0) {
    return isWordStart(lower, directIndex) ? 60 : 40;
  }

  const terms = cleanQuery.split(/\s+/u).filter(Boolean);
  if (terms.length > 1 && terms.every(term => lower.includes(term))) {
    return terms.every(term => {
      const idx = lower.indexOf(term);
      return idx >= 0 && isWordStart(lower, idx);
    }) ? 55 : 35;
  }

  return 0;
}

function keywordMatchesTerm(keywordTokens: readonly string[], term: string): boolean {
  return keywordTokens.some(token => {
    if (token === term) return true;
    // Prefix-only matching prevents a single letter from flooding results with unrelated keyword aliases.
    if (term.length >= 2 && token.startsWith(term)) return true;
    // Single-character non-ASCII queries (e.g. a single CJK character) can still match a keyword prefix.
    if (term.length === 1 && (term.codePointAt(0) ?? 0) > 0x7f && token.startsWith(term)) return true;
    return false;
  });
}

/** Scores a palette command or page against its primary label and keyword aliases. */
export function scoreRow(label: string, keywords: readonly string[], query: string): number {
  const cleanQuery = query.trim().toLocaleLowerCase();
  if (!cleanQuery) return 0;

  const labelScore = scoreText(label, cleanQuery);
  if (labelScore > 0) return labelScore;

  const tokens = keywords
    .flatMap(entry => entry.toLocaleLowerCase().split(/\s+/u))
    .filter(Boolean);
  const terms = cleanQuery.split(/\s+/u).filter(Boolean);
  if (!terms.length) return 0;

  const lowerLabel = label.toLocaleLowerCase();
  const allMatch = terms.every(term => lowerLabel.includes(term) || keywordMatchesTerm(tokens, term));
  if (!allMatch) return 0;

  if (terms.length === 1 && tokens.includes(terms[0]!)) return 30;
  return 20;
}

/**
 * Computes UTF-8 code-point ranges in `text` matching whitespace-separated terms in `query`.
 * Ranges are sorted and merged so callers can wrap them in `<mark>` without HTML injection.
 */
export function findHighlightRanges(text: string, query: string): Array<[number, number]> {
  const cleanQuery = query.trim().toLocaleLowerCase();
  if (!text || !cleanQuery) return [];

  const terms = [...new Set(cleanQuery.split(/\s+/u).filter(Boolean))];
  if (!terms.length) return [];

  // Map UTF-16 indices to code-point offsets so astral symbols stay aligned with renderHighlightedSnippet.
  const codePoints = Array.from(text);
  const lowerPoints = codePoints.map(cp => cp.toLocaleLowerCase());
  const ranges: Array<[number, number]> = [];

  for (const term of terms) {
    const termPoints = Array.from(term);
    if (!termPoints.length || termPoints.length > lowerPoints.length) continue;
    for (let start = 0; start <= lowerPoints.length - termPoints.length; start += 1) {
      let matched = true;
      for (let offset = 0; offset < termPoints.length; offset += 1) {
        if (lowerPoints[start + offset] !== termPoints[offset]) {
          matched = false;
          break;
        }
      }
      if (matched) {
        ranges.push([start, start + termPoints.length]);
      }
    }
  }

  if (!ranges.length) return [];
  ranges.sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  const merged: Array<[number, number]> = [];
  for (const [start, end] of ranges) {
    const prev = merged.at(-1);
    if (prev && start <= prev[1]) {
      prev[1] = Math.max(prev[1], end);
    } else {
      merged.push([start, end]);
    }
  }
  return merged;
}

/** Partitions cancelled items to the end of search results unless they are an exact match. */
export function partitionCancelled<T>(
  items: readonly T[],
  isCancelled: (item: T) => boolean,
  isExact: (item: T) => boolean,
): T[] {
  const active: T[] = [];
  const cancelled: T[] = [];
  for (const item of items) {
    if (isCancelled(item) && !isExact(item)) cancelled.push(item);
    else active.push(item);
  }
  return [...active, ...cancelled];
}
