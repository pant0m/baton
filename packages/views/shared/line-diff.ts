export type DiffLine = { kind: "same" | "added" | "removed"; text: string };

export type NumberedDiffLine = DiffLine & { oldNumber?: number; newNumber?: number };

/** Runs of unchanged lines a reader can expand stay collapsed into a gap. */
export type DiffSegment =
  | { kind: "lines"; lines: NumberedDiffLine[] }
  | { kind: "gap"; start: number; lines: NumberedDiffLine[] };

// Past this many line edits the middle of a diff is shown as removed then added,
// which keeps memory and time bounded for unrelated large texts.
const maxTracedEdits = 1_000;

export function splitDiffLines(text: string): string[] {
  return text === "" ? [] : text.split(/\r?\n/u);
}

/** Line diff from `before` to `after`, shortest edit script first (Myers), common ends kept as they are. */
export function diffLines(before: string, after: string, maxEdits = maxTracedEdits): DiffLine[] {
  const a = splitDiffLines(before);
  const b = splitDiffLines(after);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start += 1;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA -= 1;
    endB -= 1;
  }
  const same = (text: string): DiffLine => ({ kind: "same", text });
  const middleA = a.slice(start, endA);
  const middleB = b.slice(start, endB);
  // Every edit script needs at least |n - m| edits; a side with no lines needs no search at all.
  const searchable = middleA.length > 0 && middleB.length > 0 && Math.abs(middleA.length - middleB.length) <= maxEdits;
  const trace = searchable ? editTrace(middleA, middleB, maxEdits) : undefined;
  const middle = trace ? backtrack(middleA, middleB, trace) : [
    ...middleA.map((text): DiffLine => ({ kind: "removed", text })),
    ...middleB.map((text): DiffLine => ({ kind: "added", text })),
  ];
  return [...a.slice(0, start).map(same), ...middle, ...a.slice(endA).map(same)];
}

// Each snapshot holds the furthest x reached on diagonals -(d+1)..(d+1) before edit d.
function editTrace(a: readonly string[], b: readonly string[], maxEdits: number): Int32Array[] | undefined {
  const n = a.length;
  const m = b.length;
  const max = n + m;
  const offset = max + 1;
  const furthest = new Int32Array(2 * max + 3);
  const trace: Int32Array[] = [];
  for (let d = 0; d <= max; d += 1) {
    if (d > maxEdits) return undefined;
    trace.push(furthest.slice(offset - d - 1, offset + d + 2));
    for (let k = -d; k <= d; k += 2) {
      const down = k === -d || (k !== d && furthest[offset + k - 1]! < furthest[offset + k + 1]!);
      let x = down ? furthest[offset + k + 1]! : furthest[offset + k - 1]! + 1;
      let y = x - k;
      while (x < n && y < m && a[x] === b[y]) {
        x += 1;
        y += 1;
      }
      furthest[offset + k] = x;
      if (x >= n && y >= m) return trace;
    }
  }
  return trace;
}

function backtrack(a: readonly string[], b: readonly string[], trace: readonly Int32Array[]): DiffLine[] {
  const lines: DiffLine[] = [];
  let x = a.length;
  let y = b.length;
  for (let d = trace.length - 1; d >= 0; d -= 1) {
    const snapshot = trace[d]!;
    const at = (k: number) => snapshot[k + d + 1]!;
    const k = x - y;
    const previousK = k === -d || (k !== d && at(k - 1) < at(k + 1)) ? k + 1 : k - 1;
    const previousX = at(previousK);
    const previousY = previousX - previousK;
    while (x > previousX && y > previousY) {
      lines.push({ kind: "same", text: a[x - 1]! });
      x -= 1;
      y -= 1;
    }
    if (d > 0) {
      if (x === previousX) lines.push({ kind: "added", text: b[y - 1]! });
      else lines.push({ kind: "removed", text: a[x - 1]! });
    }
    x = previousX;
    y = previousY;
  }
  return lines.reverse();
}

export function numberDiffLines(lines: readonly DiffLine[]): NumberedDiffLine[] {
  let oldNumber = 0;
  let newNumber = 0;
  return lines.map(line => {
    if (line.kind === "added") return { ...line, newNumber: ++newNumber };
    if (line.kind === "removed") return { ...line, oldNumber: ++oldNumber };
    return { ...line, oldNumber: ++oldNumber, newNumber: ++newNumber };
  });
}

/**
 * Splits a numbered diff into visible lines and collapsible gaps, keeping `context` unchanged lines around each
 * change. A gap shorter than three lines is not worth collapsing.
 */
export function diffSegments(lines: readonly NumberedDiffLine[], context = 3): DiffSegment[] {
  const segments: DiffSegment[] = [];
  const visible = (lines: NumberedDiffLine[]) => {
    const last = segments.at(-1);
    if (last?.kind === "lines") last.lines.push(...lines);
    else segments.push({ kind: "lines", lines });
  };
  let index = 0;
  while (index < lines.length) {
    if (lines[index]!.kind !== "same") {
      visible([lines[index]!]);
      index += 1;
      continue;
    }
    let end = index;
    while (end < lines.length && lines[end]!.kind === "same") end += 1;
    const keepBefore = index === 0 ? 0 : context;
    const keepAfter = end === lines.length ? 0 : context;
    if (end - index - keepBefore - keepAfter < 3) {
      visible(lines.slice(index, end));
    } else {
      if (keepBefore > 0) visible(lines.slice(index, index + keepBefore));
      segments.push({ kind: "gap", start: index + keepBefore, lines: lines.slice(index + keepBefore, end - keepAfter) });
      if (keepAfter > 0) visible(lines.slice(end - keepAfter, end));
    }
    index = end;
  }
  return segments;
}

export function diffStats(lines: readonly DiffLine[]) {
  let added = 0;
  let removed = 0;
  for (const line of lines) {
    if (line.kind === "added") added += 1;
    else if (line.kind === "removed") removed += 1;
  }
  return { added, removed };
}
