import type { UnifiedMentionOption } from "../shared/unified-composer-popover";

/**
 * Editor content for a picked mention. It encodes to the `[@Name](mention://type/id)`
 * link the description composer writes, and a doc to `[doc](mention://doc/id)`.
 */
export function mentionContent(option: Pick<UnifiedMentionOption, "type" | "id" | "name" | "insertLabel">) {
  return {
    type: "mention",
    attrs: {
      href: "mention://" + option.type + "/" + option.id,
      label: option.type === "doc" ? "doc" : "@" + (option.insertLabel ?? option.name),
    },
  };
}

/** Editor content for an uploaded file: images inline, other files as a link. */
export function attachmentContent(file: { name: string; type: string }, id: string) {
  const src = "/api/attachments/" + id;
  if (file.type.startsWith("image/")) return [{ type: "image", attrs: { src, alt: file.name } }];
  return [
    { type: "text", text: file.name, marks: [{ type: "link", attrs: { href: src } }] },
    { type: "text", text: " " },
  ];
}
