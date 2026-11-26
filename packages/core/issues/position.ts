import type { MoveIssueInput } from "./schema";

/** Returns visible anchors, which may be nonadjacent on the server. With both anchors, the server places the card directly below beforeId. */
export function slotNeighbours(
  column: readonly { id: string }[], dropIndex: number, movedId: string,
): Pick<MoveIssueInput, "beforeId" | "afterId"> {
  const remaining = column.filter(card => card.id !== movedId);
  const index = Math.max(0, Math.min(remaining.length, Math.trunc(dropIndex)));
  return { beforeId: remaining[index - 1]?.id ?? null, afterId: remaining[index]?.id ?? null };
}
