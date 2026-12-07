const TAB_MAX = 144;
const TAB_MIN = 96;
const TAB_GAP = 4;
const MORE_WIDTH = 44;

/**
 * How many tabs fit in `width` and how wide each one is. Tabs shrink from their full width down to a minimum
 * before any move into the overflow menu, so the bar never paints past its own area.
 */
export function fitTabs(width: number | undefined, total: number): { capacity: number | undefined; width: number } {
  if (width === undefined) return { capacity: undefined, width: TAB_MAX };
  if (total === 0) return { capacity: 0, width: TAB_MAX };
  const share = (count: number, room: number) => Math.min(TAB_MAX, Math.floor(room / count) - TAB_GAP);
  if (total * (TAB_MIN + TAB_GAP) <= width + TAB_GAP) return { capacity: total, width: share(total, width + TAB_GAP) };
  const room = width - MORE_WIDTH + TAB_GAP;
  const capacity = Math.max(0, Math.floor(room / (TAB_MIN + TAB_GAP)));
  return { capacity, width: capacity === 0 ? TAB_MIN : share(capacity, room) };
}
