import * as fc from "fast-check";
import { describe, expect, it } from "vitest";
import { compose, merge } from "./index.ts";

const blockPool = [
  "# Title",
  "Paragraph alpha",
  "Paragraph beta",
  "- item one\n- item two",
  "> quote block",
  "```ts\nconst x = 1;\n```",
  "| a | b |\n| - | - |\n| 1 | 2 |",
  "---",
  "Footer note",
];

const baseBlocksArb = fc
  .array(fc.tuple(fc.constantFrom(...blockPool), fc.boolean()), { minLength: 2, maxLength: 7 })
  .map((items) => items.map(([blk, tag], i) => (tag ? `${blk} [${String.fromCharCode(65 + i)}]` : blk)));

type EditOp =
  | { kind: "replace"; idx: number; text: string }
  | { kind: "insert"; idx: number; text: string }
  | { kind: "delete"; idx: number };

const editOpsArb = (prefix: string): fc.Arbitrary<EditOp[]> =>
  fc.array(
    fc.oneof(
      fc.record({
        kind: fc.constant<"replace">("replace"),
        idx: fc.nat({ max: 10 }),
        text: fc.stringMatching(/^[a-z0-9]{2,6}$/).map((s) => `${prefix}_edit_${s}`),
      }),
      fc.record({
        kind: fc.constant<"insert">("insert"),
        idx: fc.nat({ max: 10 }),
        text: fc.stringMatching(/^[a-z0-9]{2,6}$/).map((s) => `${prefix}_new_${s}`),
      }),
      fc.record({
        kind: fc.constant<"delete">("delete"),
        idx: fc.nat({ max: 10 }),
      }),
    ),
    { maxLength: 3 },
  );

function applyOps(base: readonly string[], ops: readonly EditOp[]): string[] {
  const out = [...base];
  for (const op of ops) {
    if (op.kind === "replace" && out.length > 0) {
      out[op.idx % out.length] = op.text;
    } else if (op.kind === "insert") {
      out.splice(op.idx % (out.length + 1), 0, op.text);
    } else if (op.kind === "delete" && out.length > 1) {
      out.splice(op.idx % out.length, 1);
    }
  }
  return out;
}

describe("P4: Three-way merge algebraic laws and Go/TS parity", () => {
  it("satisfies identity, agreement, and commutativity across arbitrary block edits", () => {
    fc.assert(
      fc.property(baseBlocksArb, editOpsArb("left"), editOpsArb("right"), (baseBlocks, leftOps, rightOps) => {
        const base = baseBlocks.join("\n\n");
        const left = applyOps(baseBlocks, leftOps).join("\n\n");
        const right = applyOps(baseBlocks, rightOps).join("\n\n");

        // Identity laws.
        expect(merge(base, base, right)).toBe(right);
        expect(merge(base, left, base)).toBe(left);

        // Agreement / idempotence law.
        expect(merge(base, left, left)).toBe(left);

        // Symmetry / commutativity of clean merges.
        const lr = merge(base, left, right);
        const rl = merge(base, right, left);
        expect(lr).toBe(rl);

        // compose with a conflict resolver always returns a string (never null).
        const resolved = compose(base, left, right, (_b, direct) => direct.join(""));
        expect(typeof resolved).toBe("string");
      }),
      { numRuns: 150 },
    );
  });

  it("merges disjoint edits safely (and non-adjacent unique-block edits always cleanly)", () => {
    fc.assert(
      fc.property(
        fc.integer({ min: 3, max: 8 }),
        fc.nat({ max: 20 }),
        fc.nat({ max: 20 }),
        (n, rawA, rawB) => {
          const base = Array.from({ length: n }, (_, i) => `UniqueBlock_${i}_body`);
          const a = rawA % n;
          let b = rawB % n;
          if (a === b) b = (a + 1) % n;

          const left = [...base];
          const right = [...base];
          left[a] = `LeftEdited_${a}`;
          right[b] = `RightEdited_${b}`;

          const want = [...base];
          want[a] = left[a]!;
          want[b] = right[b]!;

          const got = merge(base.join("\n\n"), left.join("\n\n"), right.join("\n\n"));
          if (Math.abs(a - b) >= 2) {
            expect(got).toBe(want.join("\n\n"));
          } else if (got !== null) {
            expect(got).toBe(want.join("\n\n"));
          }
        },
      ),
      { numRuns: 150 },
    );
  });

  it("matches Go docmerge cross-language parity vectors identically", () => {
    const vectors: {
      name: string;
      base: string;
      current: string;
      submitted: string;
      want: string | null;
    }[] = [
      {
        name: "disjoint_paragraphs",
        base: "# Spec\n\nAlpha\n\nBeta\n\nGamma",
        current: "# Spec\n\nAlpha edited\n\nBeta\n\nGamma",
        submitted: "# Spec\n\nAlpha\n\nBeta\n\nGamma edited",
        want: "# Spec\n\nAlpha edited\n\nBeta\n\nGamma edited",
      },
      {
        name: "convergent_same_edit",
        base: "A\n\nB\n\nC",
        current: "A\n\nB2\n\nC",
        submitted: "A\n\nB2\n\nC",
        want: "A\n\nB2\n\nC",
      },
      {
        name: "divergent_same_block_conflicts",
        base: "A\n\nB\n\nC",
        current: "A\n\nLeft\n\nC",
        submitted: "A\n\nRight\n\nC",
        want: null,
      },
      {
        name: "insert_at_distinct_seams",
        base: "One\n\nTwo\n\nThree",
        current: "Intro\n\nOne\n\nTwo\n\nThree",
        submitted: "One\n\nTwo\n\nThree\n\nOutro",
        want: "Intro\n\nOne\n\nTwo\n\nThree\n\nOutro",
      },
      {
        name: "code_fence_and_table_disjoint",
        base: "```go\nvar x = 1\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd",
        current: "```go\nvar x = 2\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd",
        submitted: "```go\nvar x = 1\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd updated",
        want: "```go\nvar x = 2\n```\n\n| k | v |\n| - | - |\n| a | 1 |\n\nEnd updated",
      },
    ];
    for (const v of vectors) {
      expect(merge(v.base, v.current, v.submitted), v.name).toBe(v.want);
    }
  });
});
