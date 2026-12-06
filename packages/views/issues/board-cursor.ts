/**
 * The card beside the focused one on a board: same row in the nearest non-empty
 * column in that direction, or that column's last card when it is shorter.
 */
export function boardNeighbor(columns: readonly (readonly string[])[], focusedId: string, direction: 1 | -1): string | undefined {
  const column = columns.findIndex(ids => ids.includes(focusedId));
  if (column < 0) return undefined;
  const row = columns[column]!.indexOf(focusedId);
  for (let next = column + direction; next >= 0 && next < columns.length; next += direction) {
    const ids = columns[next]!;
    if (ids.length) return ids[Math.min(row, ids.length - 1)];
  }
  return undefined;
}
