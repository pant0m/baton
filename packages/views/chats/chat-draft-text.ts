/** Adds a block (a prompt or a quotation) to a chat draft as its own paragraph, keeping what is already typed. */
export function appendDraftBlock(draft: string, block: string): string {
  const kept = draft.trimEnd();
  return kept ? `${kept}\n\n${block}` : block;
}
