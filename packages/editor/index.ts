import {
  Extension,
  Mark as ExtensionMark,
  Node as ExtensionNode,
  getSchema,
  mergeAttributes,
} from "@tiptap/core";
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
import { anchors } from "./merge.ts";
import { markdown, sourceBlocks } from "./blocks.ts";
export { splitBlocks, authorColor, authorsForBlocks } from "./blocks.ts";
export { splitChunks } from "./chunks.ts";
export { merge, compose, anchors } from "./merge.ts";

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
        sourceStart: { default: null, rendered: false },
        originalContent: { default: null, rendered: false },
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
declare module "@tiptap/core" {
  interface Commands<ReturnType> {
    highlight: {
      setHighlight: () => ReturnType;
      toggleHighlight: () => ReturnType;
      unsetHighlight: () => ReturnType;
    };
  }
}

export const Highlight = ExtensionMark.create({
  name: "highlight",
  parseHTML() {
    return [{ tag: "mark" }];
  },
  renderHTML({ HTMLAttributes }) {
    return ["mark", mergeAttributes(HTMLAttributes), 0];
  },
  addCommands() {
    return {
      setHighlight:
        () =>
        ({ commands }) =>
          commands.setMark(this.name),
      toggleHighlight:
        () =>
        ({ commands }) =>
          commands.toggleMark(this.name),
      unsetHighlight:
        () =>
        ({ commands }) =>
          commands.unsetMark(this.name),
    };
  },
  addKeyboardShortcuts() {
    return {
      "Mod-Shift-h": () => this.editor.commands.toggleHighlight(),
    };
  },
});

export const extensions = [
  Highlight,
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
    addAttributes: () => ({
      href: { default: "" },
      label: { default: "" },
      linkSource: { default: null, rendered: false },
    }),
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

function fromInlineChildren(
  schema: Schema,
  items: readonly RootContent[],
  source: string,
  definitions: Map<string, Definition>,
  marks: readonly Mark[],
): PMNode[] {
  const result: PMNode[] = [];
  for (let i = 0; i < items.length; i++) {
    const item = items[i]!;
    if (item.type === "html" && /^<mark>$/i.test(item.value)) {
      let depth = 1;
      let close = -1;
      for (let j = i + 1; j < items.length; j++) {
        const candidate = items[j]!;
        if (candidate.type === "html" && /^<mark>$/i.test(candidate.value)) {
          depth++;
        } else if (
          candidate.type === "html" &&
          /^<\/mark>$/i.test(candidate.value)
        ) {
          depth--;
          if (depth === 0) {
            close = j;
            break;
          }
        }
      }
      if (close > i + 1 && schema.marks.highlight) {
        const inner = items.slice(i + 1, close);
        const nextMarks = marks.some((m) => m.type.name === "highlight")
          ? marks
          : [...marks, schema.mark("highlight")];
        result.push(
          ...fromInlineChildren(schema, inner, source, definitions, nextMarks),
        );
        i = close;
        continue;
      }
    }
    result.push(
      ...fromMarkdown(schema, item, source, definitions, true, marks),
    );
  }
  return result;
}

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
      ? asInline
        ? fromInlineChildren(
            schema,
            n.children as readonly RootContent[],
            source,
            definitions,
            inherited,
          )
        : n.children.flatMap((c) =>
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
            {
              href: n.url,
              label: n.children[0].value,
              linkSource: source.slice(
                n.position!.start.offset,
                n.position!.end.offset,
              ),
            },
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
                  fromInlineChildren(
                    schema,
                    cell.children as readonly RootContent[],
                    source,
                    definitions,
                    [],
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
  // A single plain paragraph needs neither a Markdown token stream nor an AST.
  // Avoid their per-character allocations for large legacy text documents.
  if (/^[\p{L}\p{N}][\p{L}\p{N} ]*$/u.test(source) && !source.endsWith(" ")) {
    const parsed = target.node("paragraph", null, target.text(source));
    const paragraph = parsed.type.create(
      {
        ...parsed.attrs,
        leadingBom: bom,
        source: bom ? "\uFEFF" + source : source,
        sourceStart: 0,
        originalContent: JSON.stringify(parsed.toJSON()),
      },
      parsed.content,
    );
    originals.set(paragraph.attrs, paragraph);
    return target.node("doc", { bom }, [paragraph]);
  }
  const tree = markdown.parse(source);
  const blocks = sourceBlocks(source, tree);
  const definitions = new Map<string, Definition>();
  for (const n of tree.children)
    if (n.type === "definition" && !definitions.has(n.identifier))
      definitions.set(n.identifier, n);
  let offset = bom ? 1 : 0;
  let index = 0;
  const nodes = blocks.map((raw, i) => {
    const end = offset - (bom ? 1 : 0) + raw.length;
    const ast = tree.children[index];
    const single =
      ast &&
      ast.position!.end.offset! <= end &&
      (index + 1 >= tree.children.length ||
        tree.children[index + 1]!.position!.start.offset! >= end);
    const parsed = single
      ? fromMarkdown(target, ast, source, definitions)[0]!
      : raw.trim()
        ? target.node("rawBlock", { value: raw.trimEnd() })
        : target.node("paragraph");
    while (
      index < tree.children.length &&
      tree.children[index]!.position!.start.offset! < end
    )
      index++;
    const bytes = bom && !i ? "\uFEFF" + raw : raw;
    const node = parsed.type.create(
      {
        ...parsed.attrs,
        leadingBom: bom && !i,
        source: bytes,
        sourceStart: i ? offset : 0,
        // Reference definitions can live outside this range. Retain their
        // decoded meaning when the CRDT reconstructs the node in another process.
        originalContent: JSON.stringify(parsed.toJSON()),
      },
      parsed.content,
    );
    offset += raw.length;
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
    ["strong", "emphasis", "delete", "link", "highlight"].includes(item.type) &&
    previous.url === item.url &&
    previous.title === item.title &&
    previous.children &&
    item.children
  ) {
    for (const child of item.children) appendInline(previous.children, child);
  } else result.push(item);
}
function expandHighlights(node: Ast): Ast {
  if (!node.children) return node;
  const expanded: Ast[] = [];
  for (const child of node.children) {
    if (child.type === "highlight") {
      const inner = expandHighlights(child);
      expanded.push(
        { type: "html", value: "<mark>" },
        ...(inner.children ?? []),
        { type: "html", value: "</mark>" },
      );
    } else {
      expanded.push(expandHighlights(child));
    }
  }
  return { ...node, children: expanded };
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
      if (typeof n.attrs.linkSource === "string") {
        const link = markdown.parse(n.attrs.linkSource).children[0];
        const inline = link?.type === "paragraph" ? link.children[0] : null;
        if (
          inline?.type === "link" &&
          inline.url === n.attrs.href &&
          inline.children.length === 1 &&
          inline.children[0]?.type === "text" &&
          inline.children[0].value === n.attrs.label
        ) {
          ast = { type: "html", value: n.attrs.linkSource };
          break;
        }
      }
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
      {
        bold: "strong",
        italic: "emphasis",
        strike: "delete",
        highlight: "highlight",
      } as Record<string, string>
    )[mark.type.name];
    if (type) ast = { type, children: [ast] };
  }
  return ast;
}
function unchanged(node: PMNode) {
  if (typeof node.attrs.source !== "string") return false;
  const original = originals.get(node.attrs);
  if (original) return original.eq(node);
  const strip = (n: PMNode) =>
    n.type.create(
      {
        ...n.attrs,
        source: null,
        sourceStart: null,
        leadingBom: false,
        originalContent: null,
      },
      n.content,
      n.marks,
    );
  if (typeof node.attrs.originalContent === "string")
    return JSON.stringify(strip(node).toJSON()) === node.attrs.originalContent;
  const fromSource = decode(node.attrs.source, node.type.schema).firstChild;
  return fromSource && strip(fromSource).eq(strip(node));
}
function serialize(node: PMNode) {
  return (
    markdown
      .stringify({
        type: "root",
        children: [expandHighlights(astNode(node)) as RootContent],
      })
      .replace(/\n$/, "") + (node.attrs.source?.match(/[\r\n]*$/)?.[0] ?? "")
  );
}
export function encodeBlock(node: PMNode): string {
  const cached = serialized.get(node);
  if (cached !== undefined) return cached;
  const result = unchanged(node) ? node.attrs.source : serialize(node);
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
function unclosedHtmlTerminator(raw: string): string | null {
  const body = raw.replace(/^(?:[ \t]*\r?\n)* {0,3}/, "");
  const tag = body.match(
    /^<(script|pre|style|textarea)(?=[\t\r\n >]|$)/i,
  )?.[1];
  if (tag) {
    return /<\/(?:script|pre|style|textarea)>/i.test(body)
      ? null
      : `</${tag.toLowerCase()}>`;
  }
  if (body.startsWith("<!--")) return body.includes("-->") ? null : "-->";
  if (body.startsWith("<?")) return body.includes("?>") ? null : "?>";
  if (body.startsWith("<![CDATA[")) return body.includes("]]>") ? null : "]]>";
  if (/^<![A-Za-z]/.test(body)) return body.includes(">") ? null : ">";
  return null;
}
export function encodeParts(doc: PMNode): string[] {
  const nodes = doc.content.content;
  const bom = doc.attrs.bom || nodes.some((n) => n.attrs.leadingBom);
  const parts = nodes.map(encodeBlock);
  // A reversal of source order creates a new seam. Regenerate the moved
  // node while leaving siblings shifted by insertion or deletion untouched.
  const order = nodes.flatMap((n) =>
    typeof n.attrs.sourceStart === "number"
      ? [String(n.attrs.sourceStart)]
      : [],
  );
  const movedOffsets = new Set<string>();
  if (order.some((v, i) => i > 0 && Number(v) <= Number(order[i - 1]))) {
    const original = order.slice().sort((a, b) => Number(a) - Number(b));
    const kept = new Set(
      anchors(original, order, order).map(([, i]) => order[i]),
    );
    for (const offset of order) if (!kept.has(offset)) movedOffsets.add(offset);
  }
  const preserved = nodes.map((node, i) => {
    const moved = movedOffsets.has(String(node.attrs.sourceStart));
    if (moved) parts[i] = serialize(node);
    if (node.attrs.leadingBom && parts[i]!.startsWith("\uFEFF"))
      parts[i] = parts[i]!.slice(1);
    return !moved && encodeBlock(node) === node.attrs.source;
  });
  for (let i = 1; i < nodes.length; i++) {
    const left = nodes[i - 1]!,
      right = nodes[i]!;
    if (
      preserved[i - 1] &&
      preserved[i] &&
      left.attrs.sourceStart + left.attrs.source.length ===
        right.attrs.sourceStart
    )
      continue;
    let a = parts[i - 1]!,
      b = parts[i]!;
    const separated = (x: string, y: string) => {
      const joined = x + y;
      const spans = sourceBlocks(joined, markdown.parse(joined));
      return spans.length === 2 && spans[0] === x;
    };
    if (separated(a, b)) continue;
    if (left.type.name === "rawBlock") {
      const terminator = unclosedHtmlTerminator(a);
      if (terminator) a += (a.endsWith("\n") ? "" : "\n") + terminator;
    }
    if (left.type.name === "codeBlock") {
      const fence = a.match(/^(?:[ \t]*\r?\n)* {0,3}(`{3,}|~{3,})/)?.[1];
      if (
        fence &&
        !a
          .split(/\r\n|\r|\n/)
          .slice(1)
          .some((line) =>
            line.match(/^ {0,3}(`+|~+)[ \t]*$/)?.[1]?.startsWith(fence),
          )
      )
        a += (a.endsWith("\n") ? "" : "\n") + fence;
    }
    if (!/\n[ \t]*\r?\n$/.test(a)) a += a.endsWith("\n") ? "\n" : "\n\n";
    if (
      !separated(a, b) &&
      left.type.name.endsWith("List") &&
      right.type.name.endsWith("List")
    ) {
      const marker = (s: string) =>
        s
          .match(/^\s*(?:\d+([.)])|([-+*]))/)
          ?.slice(1)
          .find(Boolean) ?? "";
      if (preserved[i] && !preserved[i - 1]) a = separateList(a, marker(b));
      else b = separateList(b, marker(a));
    }
    parts[i - 1] = a;
    parts[i] = b;
  }
  if (bom && parts.length) parts[0] = "\uFEFF" + parts[0];
  return parts;
}
export function encode(doc: PMNode): string {
  return encodeParts(doc).join("");
}
