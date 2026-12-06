import { execFileSync } from "node:child_process";
import { expect, it } from "vitest";
import { splitChunks } from "./chunks.ts";
import { merge, anchors } from "./merge.ts";

type Triple = [string, string, string];

// Enumerate every ordered subset. Reverse comparison selects the same
// earliest end/predecessor tie-break without a production LIS or gap walker.
function oracle(texts: Triple) {
  const docs = texts.map(splitChunks);
  const base = docs[0]!;
  const candidates = base.filter((t) =>
    docs.every((d) => d.indexOf(t) >= 0 && d.indexOf(t) === d.lastIndexOf(t)),
  );
  let best: string[] = [];
  for (let bits = 1; bits < 2 ** candidates.length; bits++) {
    const chain = candidates.filter((_, i) => bits & (1 << i));
    if (
      chain.length > best.length &&
      docs.every((d) =>
        chain.every((t, i) => !i || d.indexOf(t) > d.indexOf(chain[i - 1]!)),
      )
    )
      best = chain;
  }
  const gaps = docs.map((d) => {
    let offset = 0;
    return [...best, null].map((anchor) => {
      const end = anchor === null ? d.length : d.indexOf(anchor);
      const gap = d.slice(offset, end);
      offset = end + 1;
      return gap;
    });
  });
  const pieces: string[] = [];
  for (let i = 0; i <= best.length; i++) {
    const [b, c, s] = gaps.map((g) => g[i]!.join(""));
    if (c !== b && s !== b && c !== s) return { text: null, chain: best };
    pieces.push(...gaps[c === b ? 2 : 1]![i]!);
    if (i < best.length) pieces.push(best[i]!);
  }
  const result = pieces.join("");
  return {
    text:
      JSON.stringify(splitChunks(result)) === JSON.stringify(pieces)
        ? result
        : null,
    chain: best,
  };
}
it("matches exhaustive anchor and replacement oracle in both languages", () => {
  let state = 99;
  const next = (n: number) =>
    ((state = (Math.imul(state, 1664525) + 1013904223) >>> 0) >>> 8) % n;
  const tokens = [
    "a",
    "a ",
    "a  ",
    "---",
    "- row",
    "| row |",
    "~~~\n\nx\n~~~",
    "~~~",
    "😀",
    "\ufeff",
    "\r",
    "x",
    "z",
  ];
  const cases: Triple[] = Array.from({ length: 10000 }, () => {
    const base = Array.from(
      { length: 1 + next(8) },
      () => tokens[next(tokens.length)]!,
    );
    const edit = () => {
      const side = [...base];
      for (let i = 0, n = 1 + next(3); i < n; i++) {
        const at = next(side.length + 1);
        if (next(3) === 0 && side.length)
          side.splice(at, 0, ...side.splice(next(side.length), 1));
        else
          side.splice(
            at,
            next(2),
            ...(next(4) ? [tokens[next(tokens.length)]!] : []),
          );
      }
      return side;
    };
    const sep = next(2) ? "\n\n" : "\r\n\r\n",
      tail = next(2) ? "" : sep;
    return [base, edit(), edit()].map((a) => a.join(sep) + tail) as Triple;
  });
  const go: { Text: string | null; Anchors: string[] }[] = JSON.parse(
    execFileSync("go", ["run", "./internal/docmerge/testdata/merge.go"], {
      cwd: new URL("../../server/", import.meta.url),
      input: JSON.stringify(cases),
      encoding: "utf8",
      maxBuffer: 8 << 20,
    }),
  );
  let conflicts = 0;
  cases.forEach((c, i) => {
    const expected = oracle(c);
    const chunks = c.map(splitChunks) as [string[], string[], string[]];
    expect(anchors(...chunks).map(([j]) => chunks[0][j])).toEqual(
      expected.chain,
    );
    expect(go[i]!.Anchors).toEqual(expected.chain);
    if (expected.text === null) conflicts++;
    expect(merge(...c)).toBe(expected.text);
    expect(go[i]!.Text).toBe(expected.text);
  });
  console.info({ cases: cases.length, conflicts });
}, 30000);
