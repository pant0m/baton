import { Extension, Node as ExtensionNode, getSchema } from "@tiptap/core";
import StarterKit from "@tiptap/starter-kit";
import Image from "@tiptap/extension-image";
import {
  BulletList,
  OrderedList,
  TaskItem,
  TaskList,
} from "@tiptap/extension-list";
import { TableKit, TableCell, TableHeader } from "@tiptap/extension-table";
import { Plugin } from "@tiptap/pm/state";
import type { Node as PMNode, Mark, Schema } from "@tiptap/pm/model";
import type { RootContent, Definition } from "mdast";
import { markdown, sourceBlocks } from "./blocks.ts";
export { splitBlocks, authorColor } from "./blocks.ts";
export { merge, splitForMerge } from "./merge.ts";

function rawNode(name: string, inline: boolean) {
  return ExtensionNode.create({
    name,
    inline,
    group: inline ? "inline" : "block",
    atom: true,
    addAttributes: () => ({ value: { default: "", rendered: false } }),
    renderHTML: ({ node }) => [
      inline ? "span" : "pre",
      { class: "font-mono" },
      node.attrs.value,
    ],
  });
}
const blockTypes = [
  "heading",
  "paragraph",
  "bulletList",
  "orderedList",
  "taskList",
  "blockquote",
  "codeBlock",
  "table",
  "horizontalRule",
  "rawBlock",
];
const sourceAttribute = Extension.create({
  name: "markdownSource",
  // setContent replaces the root's children. Copy the decoded document mark
  // to the root so deleting or moving the first paragraph cannot discard it.
  addProseMirrorPlugins: () => [
    new Plugin({
      appendTransaction(transactions, _old, state) {
        if (
          !transactions.some((tr) => tr.getMeta("preventUpdate") !== undefined)
        )
          return null;
        const bom = state.doc.firstChild?.attrs.leadingBom === true;
        return bom === state.doc.attrs.bom
          ? null
          : state.tr.setDocAttribute("bom", bom);
      },
    }),
  ],
  addGlobalAttributes: () => [
    {
      types: ["doc"],
      attributes: { bom: { default: false, rendered: false } },
    },
    {
      types: blockTypes,
      attributes: {
        source: { default: null, rendered: false },
        leadingBom: { default: false, rendered: false },
      },
    },
    {
      types: ["table"],
      attributes: { align: { default: null, rendered: false } },
    },
    {
      types: ["codeBlock"],
      attributes: { meta: { default: null, rendered: false } },
    },
  ],
});
export const extensions = [
  StarterKit.configure({
    bulletList: false,
    orderedList: false,
    link: { protocols: ["mention"], openOnClick: false, autolink: false },
    underline: false,
    trailingNode: false,
  }),
  BulletList.extend({ content: "(listItem | taskItem)+" }),
  OrderedList.extend({ content: "(listItem | taskItem)+" }),
  TaskList,
  TaskItem.configure({ nested: true }),
  TableKit.configure({ tableCell: false, tableHeader: false }),
  TableCell.extend({ content: "paragraph" }),
  TableHeader.extend({ content: "paragraph" }),
  Image.configure({ inline: true }),
  ExtensionNode.create({
    name: "mention",
    group: "inline",
    inline: true,
    atom: true,
    addAttributes: () => ({ href: { default: "" }, label: { default: "" } }),
    renderHTML: ({ node }) => [
      "span",
      { "data-mention-kind": node.attrs.href.split("/")[2] },
      node.attrs.label,
    ],
    renderText: ({ node }) => node.attrs.label,
  }),
  rawNode("rawInline", true),
  rawNode("rawBlock", false),
  sourceAttribute,
];
export const schema = getSchema(extensions);
const originals = new WeakMap<object, PMNode>();
const serialized = new WeakMap<PMNode, string>();

function fromMarkdown(
  schema: Schema,
  n: RootContent,
  source: string,
  definitions: Map<string, Definition>,
  inline = false,
  marks: readonly Mark[] = [],
): PMNode[] {
  const children = (asInline = false, inherited = marks) =>
    "children" in n
      ? n.children.flatMap((c) =>
          fromMarkdown(schema, c, source, definitions, asInline, inherited),
        )
      : [];
  const node = (
    type: string,
    attrs: Record<string, unknown> | null,
    content: PMNode[] = [],
  ) => [schema.node(type, attrs, content)];
  switch (n.type) {
    case "html":
      return [
        schema.node(
          inline ? "rawInline" : "rawBlock",
          { value: n.value },
          undefined,
          marks,
        ),
      ];
    case "text":
      return n.value ? [schema.text(n.value, marks)] : [];
    case "inlineCode":
      return [schema.text(n.value, [...marks, schema.mark("code")])];
    case "link":
    case "strong":
    case "emphasis":
    case "delete": {
      // ProseMirror cannot attach a link mark to zero characters.
      if (n.type === "link" && n.children.length === 0) break;
      if (
        n.type === "link" &&
        /^mention:\/\/(agent|member|squad|issue|project|workflow|doc)\//.test(
          n.url,
        ) &&
        n.children.length === 1 &&
        n.children[0]?.type === "text"
      ) {
        return [
          schema.node(
            "mention",
            { href: n.url, label: n.children[0].value },
            undefined,
            marks,
          ),
        ];
      }
      const mark =
        n.type === "link"
          ? schema.mark("link", { href: n.url, title: n.title })
          : schema.mark(
              { strong: "bold", emphasis: "italic", delete: "strike" }[n.type],
            );
      return children(true, [...marks, mark]);
    }
    case "linkReference":
    case "imageReference": {
      const def = definitions.get(n.identifier);
      if (!def || (n.type === "linkReference" && !n.children.length)) break;
      return n.type === "linkReference"
        ? children(true, [
            ...marks,
            schema.mark("link", { href: def.url, title: def.title }),
          ])
        : [
            schema.node(
              "image",
              { src: def.url, alt: n.alt, title: def.title },
              undefined,
              marks,
            ),
          ];
    }
    case "paragraph":
      return node("paragraph", null, children(true));
    case "heading":
      return node("heading", { level: n.depth }, children(true));
    case "blockquote": {
      const blocks = children();
      return node(
        "blockquote",
        null,
        blocks.length ? blocks : [schema.node("paragraph")],
      );
    }
    case "code":
      return node(
        "codeBlock",
        { language: n.lang, meta: n.meta },
        n.value ? [schema.text(n.value)] : [],
      );
    case "thematicBreak":
      return node("horizontalRule", null);
    case "break":
      return [schema.node("hardBreak", null, undefined, marks)];
    case "image":
      return [
        schema.node(
          "image",
          { src: n.url, alt: n.alt, title: n.title },
          undefined,
          marks,
        ),
      ];
    case "list": {
      const tasks = n.children.every((item) => item.checked != null);

      return node(
        n.ordered ? "orderedList" : tasks ? "taskList" : "bulletList",
        n.ordered ? { start: n.start } : null,
        n.children.map((item) => {
          const content = item.children.flatMap((c) =>
            fromMarkdown(schema, c, source, definitions),
          );
          if (content[0]?.type.name !== "paragraph")
            content.unshift(schema.node("paragraph"));
          return schema.node(
            item.checked != null ? "taskItem" : "listItem",
            item.checked != null ? { checked: item.checked } : null,
            content,
          );
        }),
      );
    }
    case "table":
      return node(
        "table",
        { align: n.align },
        n.children.map((row, index) =>
          schema.node(
            "tableRow",
            null,
            row.children.map((cell) =>
              schema.node(index ? "tableCell" : "tableHeader", null, [
                schema.node(
                  "paragraph",
                  null,
                  cell.children.flatMap((c) =>
                    fromMarkdown(schema, c, source, definitions, true),
                  ),
                ),
              ]),
            ),
          ),
        ),
      );
  }
  return [
    schema.node(
      inline ? "rawInline" : "rawBlock",
      { value: source.slice(n.position?.start.offset, n.position?.end.offset) },
      undefined,
      marks,
    ),
  ];
}

export function decode(source: string, target: Schema = schema): PMNode {
  const bom = source.startsWith("\uFEFF");
  if (bom) source = source.slice(1);
  const tree = markdown.parse(source);
  const blocks = sourceBlocks(source, tree);
  const definitions = new Map<string, Definition>();
  for (const n of tree.children)
    if (n.type === "definition" && !definitions.has(n.identifier))
      definitions.set(n.identifier, n);
  let offset = 0,
    index = 0;
  const nodes = blocks.map((raw, i) => {
    const end = offset + raw.length;
    while (
      index < tree.children.length &&
      tree.children[index]!.position!.end.offset! <= offset
    )
      index++;
    const ast = tree.children[index];
    const next = tree.children[index + 1];
    const matches =
      ast &&
      ast.position!.start.offset! >= offset &&
      ast.position!.end.offset! <= end &&
      (!next || next.position!.start.offset! >= end);
    // Goldmark can group several definitions, or split an extended GFM
    // construct. Keep that source span as a single lossless display node.
    const parsed = matches
      ? fromMarkdown(target, ast, source, definitions)[0]!
      : raw.trim()
        ? target.node("rawBlock", { value: raw.trimEnd() })
        : target.node("paragraph");
    offset = end;
    const node = parsed.type.create(
      {
        ...parsed.attrs,
        leadingBom: bom && i === 0,
        source: bom && i === 0 ? "\uFEFF" + raw : raw,
      },
      parsed.content,
    );
    originals.set(node.attrs, node);
    return node;
  });
  return target.node(
    "doc",
    { bom },
    nodes.length
      ? nodes
      : [
          target.node(
            "paragraph",
            bom ? { leadingBom: true, source: "\uFEFF" } : null,
          ),
        ],
  );
}

interface Ast {
  type: string;
  children?: Ast[];
  value?: string;
  [key: string]: unknown;
}
// Rejoin adjacent mark spans before remark emits delimiters. A single bold
// range containing a link otherwise becomes three adjacent pairs of **.
function appendInline(result: Ast[], item: Ast) {
  const previous = result.at(-1);
  if (
    previous?.type === item.type &&
    ["strong", "emphasis", "delete", "link"].includes(item.type) &&
    previous.url === item.url &&
    previous.title === item.title &&
    previous.children &&
    item.children
  ) {
    for (const child of item.children) appendInline(previous.children, child);
  } else result.push(item);
}
function astNode(n: PMNode): Ast {
  const children = () => {
    const result: Ast[] = [];
    for (const child of n.content.content.map(astNode))
      appendInline(result, child);
    return result;
  };
  let ast: Ast;
  switch (n.type.name) {
    case "text":
      ast = { type: "text", value: n.text! };
      break;
    case "mention":
      ast = {
        type: "link",
        url: n.attrs.href,
        children: [{ type: "text", value: n.attrs.label }],
      };
      break;
    case "image":
      ast = {
        type: "image",
        url: n.attrs.src,
        alt: n.attrs.alt,
        title: n.attrs.title,
      };
      break;
    case "rawInline":
    case "rawBlock":
      ast = { type: "html", value: n.attrs.value };
      break;
    case "hardBreak":
      ast = { type: "break" };
      break;
    case "heading":
      ast = { type: "heading", depth: n.attrs.level, children: children() };
      break;
    case "codeBlock":
      ast = {
        type: "code",
        lang: n.attrs.language,
        meta: n.attrs.meta,
        value: n.textContent,
      };
      break;
    case "horizontalRule":
      ast = { type: "thematicBreak" };
      break;
    case "orderedList":
    case "bulletList":
    case "taskList":
      ast = {
        type: "list",
        ordered: n.type.name === "orderedList",
        start: n.attrs.start,
        children: children(),
      };
      break;
    case "taskItem":
    case "listItem": {
      const items = children();
      // The schema requires a leading paragraph even when Markdown starts
      // the item directly with a nested block. Emitting it ends the list.
      if (
        items.length > 1 &&
        items[0]?.type === "paragraph" &&
        !items[0].children?.length &&
        items[1]?.type !== "paragraph"
      )
        items.shift();
      ast = {
        type: "listItem",
        checked: n.attrs.checked,
        children: items,
      };
      break;
    }
    case "table":
      ast = { type: "table", align: n.attrs.align, children: children() };
      break;
    case "tableHeader":
    case "tableCell":
      ast = {
        type: "tableCell",
        children: children().flatMap((p) => p.children ?? []),
      };
      break;
    default:
      ast = { type: n.type.name, children: children() };
  }
  for (const mark of [...n.marks].reverse()) {
    if (mark.type.name === "code")
      ast = { type: "inlineCode", value: n.textContent };
    if (mark.type.name === "link")
      ast = {
        type: "link",
        url: mark.attrs.href,
        title: mark.attrs.title,
        children: [ast],
      };
    const type = (
      { bold: "strong", italic: "emphasis", strike: "delete" } as Record<
        string,
        string
      >
    )[mark.type.name];
    if (type) ast = { type, children: [ast] };
  }
  return ast;
}
export function encodeBlock(node: PMNode): string {
  const cached = serialized.get(node);
  if (cached !== undefined) return cached;
  const source = node.attrs.source;
  const original =
    originals.get(node.attrs) ??
    (source != null ? decode(source, node.type.schema).firstChild : null);
  const result =
    source != null && original?.eq(node)
      ? source
      : markdown
          .stringify({ type: "root", children: [astNode(node) as RootContent] })
          .replace(/\n$/, "") +
        (typeof source === "string"
          ? (source.match(/[\r\n]*$/)?.[0] ?? "")
          : "");
  serialized.set(node, result);
  return result;
}
function separateList(raw: string, previousMarker: string): string {
  // A blank line alone does not separate two CommonMark lists. Switch only
  // the outer items' markers, leaving nested items and code untouched.
  const list = markdown.parse(raw).children[0];
  if (list?.type !== "list") return raw;
  const replacement =
    previousMarker === "."
      ? ")"
      : previousMarker === ")"
        ? "."
        : previousMarker === "*"
          ? "-"
          : "*";
  let result = raw;
  for (const item of [...list.children].reverse()) {
    const start = item.position?.start.offset ?? 0;
    const digits = list.ordered
      ? (raw.slice(start).match(/^\d+/)?.[0]?.length ?? 0)
      : 0;
    const marker = start + digits;
    result = result.slice(0, marker) + replacement + result.slice(marker + 1);
  }
  return result;
}
export function encode(doc: PMNode): string {
  let lastMarker = "";
  const bom =
    doc.attrs.bom || doc.content.content.some((n) => n.attrs.leadingBom);
  const body = doc.content.content
    .map((node, i) => {
      let raw = encodeBlock(node);
      if (node.attrs.leadingBom && raw.startsWith("\uFEFF")) raw = raw.slice(1);
      const isList = ["orderedList", "bulletList", "taskList"].includes(
        node.type.name,
      );
      const marker = (value: string) =>
        value
          .match(/^\s*(?:\d+([.)])|([-+*]))/)
          ?.slice(1)
          .find(Boolean) ?? "";
      if (isList && lastMarker && marker(raw) === lastMarker)
        raw = separateList(raw, lastMarker);
      lastMarker = isList ? marker(raw) : "";
      const next = doc.maybeChild(i + 1);
      if (next && node.type.name === "codeBlock") {
        const lines = raw.replace(/^(?:[ \t]*\r?\n)*/, "").split(/\r?\n/);
        const fence = lines[0]?.match(/^ {0,3}(`{3,}|~{3,})/)?.[1];
        if (
          fence &&
          !lines.slice(1).some((line) => {
            const close = line.match(/^ {0,3}(`+|~+)[ \t]*$/)?.[1];
            return close?.startsWith(fence);
          })
        ) {
          // EOF implicitly closes a fence only while it is the last block.
          raw += (raw.endsWith("\n") ? "" : "\n") + fence;
        }
      }
      if (!next || /\n[ \t]*\r?\n$/.test(raw)) return raw;
      if (!raw.endsWith("\n")) return raw + "\n\n";
      // A plain paragraph can continue a paragraph, list item or quotation.
      // A heading changed into one needs an extra boundary in that context.
      if (
        next.type.name === "paragraph" &&
        [
          "paragraph",
          "bulletList",
          "orderedList",
          "taskList",
          "blockquote",
        ].includes(node.type.name)
      )
        return raw + "\n";
      return raw;
    })
    .join("");
  return (bom ? "\uFEFF" : "") + body;
}
