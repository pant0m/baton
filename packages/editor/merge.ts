import { splitChunks } from "./chunks.ts";

// In a large body, certify blank-separated, single-line blocks with the
// actual Markdown parser. Each adjacent pair must open two distinct blocks.
// Cache repeated pairs and cap the total amount sent to the parser.
export function splitForMerge(source: string): string[] | null {
  const utf8 = new TextEncoder();
  const budget = 65536;
  if (source.length < budget && utf8.encode(source).length < budget)
    return splitChunks(source);
  const lines = source.split("\n\n");
  const checked = new Set<string>();
  let remaining = budget;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!;
    if (!line || /[\r\n]/.test(line) || line.startsWith("\uFEFF"))
      return null;
    if (i === 0) continue;
    const previous = lines[i - 1]!;
    const pair = previous + "\n\n" + line;
    if (checked.has(pair)) continue;
    if (checked.size === 256 || pair.length > remaining) return null;
    remaining -= utf8.encode(pair).length;
    if (remaining < 0) return null;
    const blocks = splitChunks(pair);
    if (blocks.length !== 2 || blocks[0] !== previous + "\n\n") return null;
    checked.add(pair);
  }
  return lines.map((line, i) =>
    i + 1 === lines.length ? line : line + "\n\n",
  );
}
function sequence(blocks: string[]) {
  return blocks.flatMap((block) => {
    const key = block.replace(/[\r\n]+$/, "");
    return [key, block.slice(key.length)];
  });
}
interface Edit {
  start: number;
  end: number;
  parts: string[];
}

// Trim unchanged neighbours in place. If the changed window contains a
// surviving key at another position, its correspondence is ambiguous.
function edits(base: string[], side: string[]): Edit[] | null {
  const result: Edit[] = [];
  function compare(i: number, j: number) {
    for (let k = 0; k < 2; k++) {
      if (base[i + k] !== side[j + k])
        result.push({ start: i + k, end: i + k + 1, parts: [side[j + k]!] });
    }
  }
  let start = 0,
    end = base.length,
    right = side.length;
  while (start < end && start < right && base[start] === side[start]) {
    compare(start, start);
    start += 2;
  }
  while (start < end && start < right && base[end - 2] === side[right - 2]) {
    end -= 2;
    right -= 2;
    compare(end, right);
  }
  if (Math.max(end, right) - start > 8192) return null;
  const removed = new Set<string>();
  for (let i = start; i < end; i += 2)
    if (end !== right || base[i] !== side[i]) removed.add(base[i]!);
  for (let j = start; j < right; j += 2)
    if ((end !== right || base[j] !== side[j]) && removed.has(side[j]!))
      return null;
  if (end === right) {
    for (let i = start; i < end; i += 2) compare(i, i);
  } else {
    for (const [parts, stop] of [
      [base, end],
      [side, right],
    ] as const)
      for (let i = start; i < stop; i += 2)
        if (parts[i] === base[start - 2] || parts[i] === base[end]) return null;
    result.push({ start, end, parts: side.slice(start, right) });
  }
  return result;
}
export function merge(
  base: string,
  current: string,
  submitted: string,
): string | null {
  if (base === current || current === submitted) return submitted;
  if (base === submitted) return current;
  const baseBom = base.startsWith("\uFEFF");
  const currentBom = current.startsWith("\uFEFF");
  const submittedBom = submitted.startsWith("\uFEFF");
  const bom = baseBom === currentBom ? submittedBom : currentBom;
  if (baseBom) base = base.slice(1);
  if (currentBom) current = current.slice(1);
  if (submittedBom) submitted = submitted.slice(1);
  const baseBlocks = splitForMerge(base),
    leftBlocks = splitForMerge(current),
    rightBlocks = splitForMerge(submitted);
  if (!baseBlocks || !leftBlocks || !rightBlocks) return null;
  const original = sequence(baseBlocks);
  const left = edits(original, sequence(leftBlocks)),
    right = edits(original, sequence(rightBlocks));
  if (!left || !right) return null;
  const changes = [...left, ...right].sort(
    (a, b) => a.start - b.start || a.end - b.end,
  );
  const parts: string[] = [];
  let cursor = 0;
  let previous: Edit | undefined;
  for (const edit of changes) {
    if (previous?.start === edit.start && previous.end === edit.end) {
      if (
        previous.parts.length === edit.parts.length &&
        previous.parts.every((p, i) => p === edit.parts[i])
      )
        continue;
      return null;
    }
    if (edit.start < cursor) return null;
    for (let i = cursor; i < edit.start; i++) parts.push(original[i]!);
    for (const part of edit.parts) parts.push(part);
    cursor = edit.end;
    previous = edit;
  }
  return (bom ? "\uFEFF" : "") + parts.concat(original.slice(cursor)).join("");
}
