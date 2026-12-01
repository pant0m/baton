import { canMoveTo, slotNeighbours, type Issue, type MoveIssueInput } from "@baton/core";

type Card = Pick<Issue, "id" | "statusKey">;
type Steps = readonly { statusKey: string }[] | null;

export type DropSlot = { kind: "top" | "end" } | { kind: "card"; id: string; below?: boolean };
export type DropColumn = { statusKey: string; other?: boolean; cards: readonly { id: string }[] };

export function acceptsIssue(issue: Card, target: Pick<DropColumn, "statusKey" | "other">, steps: Steps) {
  if (target.other) return steps !== null && steps.some(step => step.statusKey === target.statusKey);
  return canMoveTo(issue, target.statusKey, steps);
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
    index = hovered + Number(!sameColumn && slot.below === true);
  }
  const neighbours = slotNeighbours(target.cards, index, issue.id);
  if (sameColumn) {
    const current = slotNeighbours(target.cards, originalIndex, issue.id);
    if (current.beforeId === neighbours.beforeId && current.afterId === neighbours.afterId) return null;
  }
  return { statusKey: target.statusKey, ...neighbours };
}

export function plannedPosition(cards: DropColumn["cards"], issueId: string, input: MoveIssueInput) {
  const remaining = cards.filter(card => card.id !== issueId);
  const position = input.afterId === null ? remaining.length + 1 : remaining.findIndex(card => card.id === input.afterId) + 1;
  return { position, count: remaining.length + 1 };
}
