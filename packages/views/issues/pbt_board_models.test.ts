// @vitest-environment node
import * as fc from "fast-check";
import { describe, expect, it } from "vitest";
import { boardNeighbor } from "./board-cursor";
import { planDrop, plannedPosition, type DropColumn, type DropSlot } from "./drop-plan";

describe("P12: Issue board pure model properties", () => {
  it("planDrop never emits a same-column no-op, never references self as neighbour, and yields valid 1-based positions", () => {
    const statuses = ["todo", "in_progress", "review", "done"] as const;
    const steps = statuses.map((statusKey) => ({ statusKey }));
    const idArb = fc.integer({ min: 1, max: 12 }).map((n) => `issue-${n}`);

    fc.assert(
      fc.property(
        fc.uniqueArray(idArb, { minLength: 1, maxLength: 8 }),
        fc.constantFrom(...statuses),
        fc.constantFrom(...statuses),
        fc.constantFrom<"top" | "end" | "card">("top", "end", "card"),
        fc.nat({ max: 10 }),
        fc.boolean(),
        (cardIds, issueStatus, targetStatus, slotKind, hoverIdx, below) => {
          const cards = cardIds.map((id) => ({ id }));
          const issueId = issueStatus === targetStatus ? cardIds[0]! : "issue-moving";
          const target: DropColumn = { statusKey: targetStatus, cards };
          const slot: DropSlot =
            slotKind === "card"
              ? { kind: "card", id: cardIds[hoverIdx % cardIds.length]!, below }
              : { kind: slotKind };

          const plan = planDrop({ id: issueId, statusKey: issueStatus }, target, slot, steps);
          if (plan === null) return;

          expect(plan.statusKey).toBe(targetStatus);
          expect(plan.beforeId).not.toBe(issueId);
          expect(plan.afterId).not.toBe(issueId);
          if (plan.beforeId !== null && plan.afterId !== null) {
            expect(plan.beforeId).not.toBe(plan.afterId);
          }

          const { position, count } = plannedPosition(cards, issueId, plan);
          expect(position).toBeGreaterThanOrEqual(1);
          expect(position).toBeLessThanOrEqual(count);
        },
      ),
      { numRuns: 200 },
    );
  });

  it("boardNeighbor selects the nearest non-empty column with row clamped to column length", () => {
    const colArb = fc.array(fc.stringMatching(/^c[0-9]{1,3}$/), { maxLength: 6 });

    fc.assert(
      fc.property(
        fc.array(colArb, { minLength: 1, maxLength: 6 }),
        fc.constantFrom<1 | -1>(1, -1),
        (rawCols, direction) => {
          // Make card IDs globally unique across columns.
          let seq = 0;
          const cols = rawCols.map((c) => c.map(() => `card-${++seq}`));
          const allCards = cols.flatMap((c, colIdx) => c.map((id, rowIdx) => ({ id, colIdx, rowIdx })));
          if (allCards.length === 0) {
            expect(boardNeighbor(cols, "missing", direction)).toBeUndefined();
            return;
          }

          for (const { id, colIdx, rowIdx } of allCards) {
            const got = boardNeighbor(cols, id, direction);
            let expectedCol = -1;
            for (let c = colIdx + direction; c >= 0 && c < cols.length; c += direction) {
              if (cols[c]!.length > 0) {
                expectedCol = c;
                break;
              }
            }
            if (expectedCol < 0) {
              expect(got).toBeUndefined();
            } else {
              const targetCol = cols[expectedCol]!;
              expect(got).toBe(targetCol[Math.min(rowIdx, targetCol.length - 1)]);
            }
          }
        },
      ),
      { numRuns: 150 },
    );
  });
});
