import { splitChunks } from "./chunks.ts";

type Point = [number, number, number];

function positions(chunks: string[]) {
  const indices = new Map<string, number>();
  chunks.forEach((text, i) => indices.set(text, indices.has(text) ? -1 : i));
  return indices;
}

export function anchors(
  base: string[],
  current: string[],
  submitted: string[],
) {
  const b = positions(base),
    c = positions(current),
    s = positions(submitted);
  const points: Point[] = [];
  base.forEach((text, i) => {
    const j = c.get(text) ?? -1,
      k = s.get(text) ?? -1;
    if (b.get(text)! >= 0 && j >= 0 && k >= 0) points.push([i, j, k]);
  });
  if (
    points.every(
      (p, i) => !i || (p[1] > points[i - 1]![1] && p[2] > points[i - 1]![2]),
    )
  )
    return points;
  // Divide by base index, sweep by current index and query a prefix maximum
  // by submitted index. Fenwick entries hold one-based predecessor IDs.
  const length = new Int32Array(points.length),
    prev = new Int32Array(points.length);
  const tree = new Int32Array(submitted.length + 1);
  const better = (a: number, b: number) =>
    !a ||
    (b &&
      (length[b - 1]! > length[a - 1]! ||
        (length[b - 1] === length[a - 1] && b < a)))
      ? b
      : a;
  function solve(lo: number, hi: number) {
    if (hi - lo <= 1) return;
    const mid = (lo + hi) >>> 1;
    solve(lo, mid);
    const order = Array.from({ length: hi - lo }, (_, i) => lo + i).sort(
      (a, b) => points[a]![1] - points[b]![1],
    );
    for (const i of order) {
      const k = points[i]![2];
      if (i < mid) {
        for (let j = k + 1; j < tree.length; j += j & -j)
          tree[j] = better(tree[j]!, i + 1);
      } else {
        let id = prev[i]!;
        for (let j = k; j > 0; j -= j & -j) id = better(id, tree[j]!);
        if (id) {
          prev[i] = id;
          length[i] = length[id - 1]! + 1;
        }
      }
    }
    for (let i = lo; i < mid; i++)
      for (let j = points[i]![2] + 1; j < tree.length; j += j & -j) tree[j] = 0;
    solve(mid, hi);
  }
  solve(0, points.length);
  let id = 0;
  points.forEach((_, i) => {
    id = better(id, i + 1);
  });
  const chain: Point[] = [];
  while (id) {
    chain.push(points[id - 1]!);
    id = prev[id - 1]!;
  }
  return chain.reverse();
}

function equal(a: string[], b: string[]) {
  return a.length === b.length && a.every((v, i) => v === b[i]);
}

export function compose(
  base: string,
  current: string,
  submitted: string,
  conflict?: (base: string[], direct: string[], draft: string[]) => string,
) {
  const b = splitChunks(base),
    c = splitChunks(current),
    s = splitChunks(submitted);
  const points = anchors(b, c, s);
  points.push([b.length, c.length, s.length]);
  const pieces: string[] = [];
  let start: Point = [0, 0, 0];
  for (const [i, j, k] of points) {
    const bg = b.slice(start[0], i),
      cg = c.slice(start[1], j),
      sg = s.slice(start[2], k);
    if (equal(cg, bg)) for (const chunk of sg) pieces.push(chunk);
    else if (equal(sg, bg) || equal(cg, sg))
      for (const chunk of cg) pieces.push(chunk);
    else if (conflict) pieces.push(conflict(bg, cg, sg));
    else return null;
    if (i < b.length) pieces.push(b[i]!);
    start = [i + 1, j + 1, k + 1];
  }
  const result = pieces.join("");
  return conflict || equal(splitChunks(result), pieces) ? result : null;
}
export function merge(base: string, current: string, submitted: string) {
  return compose(base, current, submitted);
}
export { splitChunks as splitForMerge };
