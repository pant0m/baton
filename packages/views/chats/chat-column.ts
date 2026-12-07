// Messages, the queued messages bar, the follow-up row and the composer line up on this one column.
// The full page caps the text at 56rem; the quick chat window is already narrower than that.
const fullColumn = "mx-auto w-full min-w-0 max-w-[59rem] px-4 md:px-6";
const compactColumn = "w-full min-w-0 px-3";

export function chatColumnClass(compact: boolean): string {
  return compact ? compactColumn : fullColumn;
}
