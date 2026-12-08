// @vitest-environment node
import * as fc from "fast-check";
import { describe, expect, it } from "vitest";
import { delimitedTable, parseDelimited, toTsv } from "./delimited-text";
import { diffLines, diffSegments, diffStats, numberDiffLines, splitDiffLines } from "./line-diff";
import { collapseMentions, editMentionText, expandMentions, parseMentionText, serializeMentionText } from "./mention-text";

function encodeRFC4180(rows: readonly (readonly string[])[], delimiter: string, eol: string): string {
  const quoteCell = (cell: string, forceQuote: boolean) => {
    const needsQuote = forceQuote || cell.includes(delimiter) || cell.includes('"') || cell.includes("\n") || cell.includes("\r");
    return needsQuote ? `"${cell.replaceAll('"', '""')}"` : cell;
  };
  return rows.map((row) => row.map((cell) => quoteCell(cell, row.length === 1 && cell === "")).join(delimiter)).join(eol);
}

describe("P12: Shared pure UI model properties", () => {
  it("parseDelimited round-trips RFC 4180 CSV/TSV matrices including quotes, delimiters, newlines, and BOM", () => {
    const cellArb = fc.string({ maxLength: 16 });
    const rowArb = fc.array(cellArb, { minLength: 1, maxLength: 5 });
    const matrixArb = fc
      .array(rowArb, { minLength: 1, maxLength: 8 })
      // Avoid a single empty-string row which RFC 4180 encodes as "".
      .filter((rows) => !(rows.length === 1 && rows[0]!.length === 1 && rows[0]![0] === ""));

    fc.assert(
      fc.property(
        matrixArb,
        fc.constantFrom(",", "\t"),
        fc.constantFrom("\n", "\r\n"),
        fc.boolean(),
        (rows, delimiter, eol, bom) => {
          const encoded = (bom ? "\uFEFF" : "") + encodeRFC4180(rows, delimiter, eol);
          // Avoid a single BOM-only cell whose unquoted first char is itself BOM.
          if (!bom && rows[0]![0]!.startsWith("\uFEFF")) return;
          expect(parseDelimited(encoded, delimiter)).toEqual(rows);
        },
      ),
      { numRuns: 150 },
    );

    fc.assert(
      fc.property(fc.string({ maxLength: 120 }), fc.constantFrom(",", "\t"), (raw, delimiter) => {
        const table = delimitedTable(raw, delimiter);
        for (const row of table.rows) {
          expect(row.length).toBe(table.header.length);
        }
      }),
      { numRuns: 150 },
    );

    fc.assert(
      fc.property(
        fc.array(fc.array(fc.string({ maxLength: 12 }), { minLength: 1, maxLength: 4 }), { maxLength: 6 }),
        (rows) => {
          const tsv = toTsv(rows);
          expect(tsv.includes("\r")).toBe(false);
          if (rows.length > 0) {
            const lines = tsv.split("\n");
            expect(lines.length).toBe(rows.length);
            for (let i = 0; i < rows.length; i++) {
              expect(lines[i]!.split("\t").length).toBe(rows[i]!.length);
            }
          }
        },
      ),
      { numRuns: 100 },
    );
  });

  it("line-diff reconstructs before/after losslessly, numbers monotonically, and flattens segments identically", () => {
    const lineArb = fc.constantFrom("alpha", "beta", "gamma", "delta", "epsilon", "", "  indented");
    const docArb = fc.array(lineArb, { maxLength: 20 }).map((lines) => lines.join("\n"));

    fc.assert(
      fc.property(docArb, docArb, fc.integer({ min: 0, max: 5 }), (before, after, context) => {
        const diff = diffLines(before, after);

        const reconstructedBefore = diff.filter((l) => l.kind !== "added").map((l) => l.text);
        const reconstructedAfter = diff.filter((l) => l.kind !== "removed").map((l) => l.text);
        expect(reconstructedBefore).toEqual(splitDiffLines(before));
        expect(reconstructedAfter).toEqual(splitDiffLines(after));

        // Identity diff has zero changes.
        const selfDiff = diffLines(before, before);
        expect(diffStats(selfDiff)).toEqual({ added: 0, removed: 0 });

        // Numbering is strictly monotonic 1..N on both sides.
        const numbered = numberDiffLines(diff);
        let oldSeq = 0;
        let newSeq = 0;
        for (const line of numbered) {
          if (line.kind === "same") {
            expect(line.oldNumber).toBe(++oldSeq);
            expect(line.newNumber).toBe(++newSeq);
          } else if (line.kind === "removed") {
            expect(line.oldNumber).toBe(++oldSeq);
            expect(line.newNumber).toBeUndefined();
          } else {
            expect(line.oldNumber).toBeUndefined();
            expect(line.newNumber).toBe(++newSeq);
          }
        }
        expect(oldSeq).toBe(reconstructedBefore.length);
        expect(newSeq).toBe(reconstructedAfter.length);

        // Segment collapsing is lossless when flattened.
        const flattened = diffSegments(numbered, context).flatMap((seg) => seg.lines);
        expect(flattened).toEqual(numbered);
      }),
      { numRuns: 150 },
    );
  });

  it("mention-text collapse/expand and parse/edit/serialize preserve exact markdown round-trip and range invariants", () => {
    const labelArb = fc.stringMatching(/^[A-Za-z][A-Za-z0-9_-]{1,10}$/);
    const uuidArb = fc.constantFrom(
      "00000000-0000-4000-8000-000000000001",
      "00000000-0000-4000-8000-000000000002",
      "00000000-0000-4000-8000-000000000003",
    );
    const kindArb = fc.constantFrom("member", "agent", "squad", "issue", "project", "workflow", "doc");
    const pieceArb = fc.oneof(
      fc.tuple(labelArb, kindArb, uuidArb).map(([name, kind, id]) => `[@${name}](mention://${kind}/${id})`),
      fc.constant("[@all](mention://all/all)"),
      fc.stringMatching(/^[a-z0-9 ,.!?\n]{1,12}$/),
    );
    const mdArb = fc.array(pieceArb, { minLength: 1, maxLength: 6 }).map((parts) => parts.join(" "));

    fc.assert(
      fc.property(mdArb, fc.stringMatching(/^[a-z]{0,6}$/), (md, insertText) => {
        // 1. collapseMentions + expandMentions is ALWAYS an exact round-trip.
        const collapsed = collapseMentions(md);
        expect(expandMentions(collapsed.text, collapsed.mentions)).toBe(md);

        // 2. parseMentionText + serializeMentionText is ALWAYS an exact round-trip.
        const editing = parseMentionText(md);
        expect(serializeMentionText(editing)).toBe(md);

        // 3. Appending text with editMentionText keeps ranges sorted, non-overlapping, and in-bounds.
        const nextText = editing.text + " " + insertText;
        const edited = editMentionText(editing, nextText, nextText.length);
        let prevEnd = 0;
        for (const r of edited.ranges) {
          expect(r.start).toBeGreaterThanOrEqual(prevEnd);
          expect(r.end).toBeGreaterThan(r.start);
          expect(r.end).toBeLessThanOrEqual(edited.text.length);
          prevEnd = r.end;
        }
      }),
      { numRuns: 150 },
    );
  });
});
