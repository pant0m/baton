import { canMoveTo, slotNeighbours, type Issue, type MoveIssueInput } from "@baton/core";

type Card = Pick<Issue, "id" | "statusKey">;
type Steps = readonly { statusKey: string }[] | null;

export type DropSlot = { kind: "top" | "end" } | { kind: "card"; id: string; below?: boolean };
export type DropColumn = { statusKey: string; other?: boolean; cards: readonly { id: string }[] };

export function acceptsIssue(issue: Card, target: Pick<DropColumn, "statusKey" | "other">, steps: Steps) {
  return !target.other && canMoveTo(issue, target.statusKey, steps);
}

export function planDrop(issue: Card, target: DropColumn, slot: DropSlot, steps: Steps): MoveIssueInput | null {
  if (!acceptsIssue(issue, target, steps)) return null;
  const sameColumn = issue.statusKey === target.statusKey;
  const originalIndex = target.cards.findIndex(card => card.id === issue.id);
  if (sameColumn && originalIndex < 0) return null;
  let index = slot.kind === "end" ? target.cards.length : 0;
  if (slot.kind === "card") {
    const hovered = target.cards.findIndex(card => card.id === slot.id);
    if (hovered < 0 || slot.id === issue.id) return null;
    index = hovered;
    if (slot.below !== undefined) {
      index += Number(slot.below) - Number(sameColumn && originalIndex < hovered);
    }
  }
  const neighbours = slotNeighbours(target.cards, index, issue.id);
  if (sameColumn) {
    const current = slotNeighbours(target.cards, originalIndex, issue.id);
    if (current.beforeId === neighbours.beforeId && current.afterId === neighbours.afterId) return null;
  }
  return { statusKey: target.statusKey, ...neighbours };
}
