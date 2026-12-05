import { expect, test } from "vitest";
import { diffLines, diffSegments, diffStats, numberDiffLines, type DiffLine } from "./line-diff";

const render = (lines: readonly DiffLine[]) =>
  lines.map(({ kind, text }) => `${kind === "added" ? "+" : kind === "removed" ? "-" : " "}${text}`);

test.each<[string, string, string, string[]]>([
  ["identical text", "a\nb", "a\nb", [" a", " b"]],
  ["both empty", "", "", []],
  ["text from nothing", "", "a\nb", ["+a", "+b"]],
  ["text to nothing", "a\nb", "", ["-a", "-b"]],
  ["an inserted line keeps its neighbours", "a\nc", "a\nb\nc", [" a", "+b", " c"]],
  ["a deleted line keeps its neighbours", "a\nb\nc", "a\nc", [" a", "-b", " c"]],
  ["a replaced line removes before it adds", "a\nb\nc", "a\nx\nc", [" a", "-b", "+x", " c"]],
  ["a moved block", "a\nb\nc\nd", "c\nd\na\nb", ["-a", "-b", " c", " d", "+a", "+b"]],
  ["CRLF and LF lines compare equal", "a\r\nb", "a\nb", [" a", " b"]],
  ["a trailing newline is its own line", "a\n", "a", [" a", "-"]],
])("diffLines: %s", (_name, before, after, expected) => {
  expect(render(diffLines(before, after))).toEqual(expected);
});

test("diffLines finds the shortest edit script between repeated lines", () => {
  const lines = diffLines("x\na\nx\nb\nx", "x\nb\nx\na\nx");
  expect(diffStats(lines)).toEqual({ added: 2, removed: 2 });
  expect(lines.filter(line => line.kind === "same")).toHaveLength(3);
});

test("diffLines falls back to remove-then-add when the edits exceed the budget", () => {
  const before = Array.from({ length: 6 }, (_, i) => `old ${i}`).join("\n");
  const after = Array.from({ length: 6 }, (_, i) => `new ${i}`).join("\n");
  const lines = diffLines(`keep\n${before}\nend`, `keep\n${after}\nend`, 4);
  expect(render(lines)).toEqual([
    " keep", ...before.split("\n").map(line => `-${line}`), ...after.split("\n").map(line => `+${line}`), " end",
  ]);
});

test("numberDiffLines numbers old and new sides independently", () => {
  expect(numberDiffLines(diffLines("a\nb\nc", "a\nx\nc"))).toEqual([
    { kind: "same", text: "a", oldNumber: 1, newNumber: 1 },
    { kind: "removed", text: "b", oldNumber: 2 },
    { kind: "added", text: "x", newNumber: 2 },
    { kind: "same", text: "c", oldNumber: 3, newNumber: 3 },
  ]);
});

test("diffSegments keeps context around changes and collapses the rest", () => {
  const before = Array.from({ length: 20 }, (_, i) => `line ${i + 1}`);
  const after = before.map((line, i) => (i === 9 ? "changed" : line));
  const segments = diffSegments(numberDiffLines(diffLines(before.join("\n"), after.join("\n"))), 2);
  expect(segments.map(segment => [segment.kind, segment.lines.length])).toEqual([
    ["gap", 7], ["lines", 6], ["gap", 8],
  ]);
  const [leading, visible] = segments;
  expect(leading).toMatchObject({ kind: "gap", start: 0 });
  expect(visible?.lines.map(line => line.text)).toEqual(["line 8", "line 9", "line 10", "changed", "line 11", "line 12"]);
});

test("diffSegments leaves short unchanged runs between changes visible", () => {
  const lines = numberDiffLines(diffLines("a\n1\n2\n3\nb", "x\n1\n2\n3\ny"));
  expect(diffSegments(lines, 2).map(segment => segment.kind)).toEqual(["lines"]);
});
