import { splitBlocks } from "./blocks.ts";

function sequence(source: string) {
  return splitBlocks(source).flatMap((block) => {
    const key = block.replace(/[\r\n]+$/, "");
    return [key, block.slice(key.length)];
  });
}
interface Edit {
  start: number;
  end: number;
  parts: string[];
}

// Match the longest common contiguous run, preferring the earliest base
// position and then the earliest side position, as Go's SequenceMatcher does.
function edits(base: string[], side: string[]) {
  const positions = new Map<string, number[]>();
  for (let j = 0; j < side.length; j += 2) {
    const key = side[j]!;
    if (!positions.has(key)) positions.set(key, []);
    positions.get(key)!.push(j);
  }
  const result: Edit[] = [];
  const ranges = [[0, base.length, 0, side.length]];
  while (ranges.length) {
    const [a, b, c, d] = ranges.pop()! as [number, number, number, number];
    let left = a,
      right = c,
      length = 0;
    let previous = new Map<number, number>();
    for (let i = a; i < b; i += 2) {
      const next = new Map<number, number>();
      for (const j of positions.get(base[i]!) ?? []) {
        if (j < c) continue;
        if (j >= d) break;
        const size = (previous.get(j - 2) ?? 0) + 2;
        next.set(j, size);
        if (size > length) {
          length = size;
          left = i + 2 - size;
          right = j + 2 - size;
        }
      }
      previous = next;
    }
    if (length) {
      ranges.push([a, left, c, right], [left + length, b, right + length, d]);
    } else if (b - a !== d - c) {
      result.push({ start: a, end: b, parts: side.slice(c, d) });
      continue;
    } else {
      length = b - a;
    }
    for (let i = 0; i < length; i++) {
      if (base[left + i] !== side[right + i])
        result.push({
          start: left + i,
          end: left + i + 1,
          parts: [side[right + i]!],
        });
    }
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
  const original = sequence(base);
  const changes = [
    ...edits(original, sequence(current)),
    ...edits(original, sequence(submitted)),
  ].sort((a, b) => a.start - b.start || a.end - b.end);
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
  return parts.concat(original.slice(cursor)).join("");
}
