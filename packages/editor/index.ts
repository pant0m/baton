import { Extension, Node as ExtensionNode, getSchema } from "@tiptap/core";
import StarterKit from "@tiptap/starter-kit";
import Image from "@tiptap/extension-image";
import { TaskItem, TaskList } from "@tiptap/extension-list";
import { TableKit } from "@tiptap/extension-table";
import type { Node as PMNode, Mark } from "@tiptap/pm/model";
import type { RootContent } from "mdast";
import { markdown, sourceBlocks } from "./blocks";
export { splitBlocks, authorColor } from "./blocks";
export { merge } from "./merge";

function rawNode(name: string, inline: boolean) {
  return ExtensionNode.create({
    name, inline, group: inline ? "inline" : "block", atom: true,
    addAttributes: () => ({ value: { default: "", rendered: false } }),
    renderHTML: ({ node }) => [inline ? "span" : "pre", { class: "font-mono" }, node.attrs.value],
  });
}
const blockTypes = ["heading","paragraph","bulletList","orderedList","taskList","blockquote","codeBlock","table","horizontalRule","rawBlock"];
const sourceAttribute = Extension.create({
  name: "markdownSource",
  addGlobalAttributes: () => [{ types: blockTypes, attributes: { source: { default: null, rendered: false } } }],
});
export const extensions = [
  StarterKit.configure({ link: { protocols: ["mention"], openOnClick: false, autolink: false }, underline:false, trailingNode:false }),
  TaskList, TaskItem.configure({ nested:true }), TableKit, Image.configure({ inline:true }),
  rawNode("rawInline",true), rawNode("rawBlock",false), sourceAttribute,
];
export const schema = getSchema(extensions);
const originals = new WeakMap<object, PMNode>();
const serialized = new WeakMap<PMNode, string>();

function fromMarkdown(n: RootContent, source: string, inline = false, marks: readonly Mark[] = []): PMNode[] {
  const children = (asInline = false, inherited = marks) => "children" in n ? n.children.flatMap(c => fromMarkdown(c, source, asInline, inherited)) : [];
  const node = (type: string, attrs: Record<string, unknown> | null, content: PMNode[] = []) => [schema.node(type, attrs, content)];
  switch (n.type) {
    case "text": return n.value ? [schema.text(n.value, marks)] : [];
    case "inlineCode": return [schema.text(n.value, [...marks,schema.mark("code")])];
    case "link": case "strong": case "emphasis": case "delete": {
      const mark = n.type === "link" ? schema.mark("link",{href:n.url,title:n.title}) : schema.mark({strong:"bold",emphasis:"italic",delete:"strike"}[n.type]);
      return children(true,[...marks,mark]);
    }
    case "paragraph": return node("paragraph",null,children(true));
    case "heading": return node("heading",{level:n.depth},children(true));
    case "blockquote": return node("blockquote",null,children());
    case "code": return node("codeBlock",{language:n.lang},n.value ? [schema.text(n.value)] : []);
    case "thematicBreak": return node("horizontalRule",null);
    case "break": return [schema.node("hardBreak",null,undefined,marks)];
    case "image": return [schema.node("image",{src:n.url,alt:n.alt,title:n.title},undefined,marks)];
    case "list": {
      const tasks = n.children.every(item => item.checked != null);
      if (!tasks && n.children.some(item => item.checked != null)) break;
      return node(tasks ? "taskList" : n.ordered ? "orderedList" : "bulletList", n.ordered ? {start:n.start} : null, n.children.map(item => {
        const content = item.children.flatMap(c => fromMarkdown(c,source));
        if (content[0]?.type.name !== "paragraph") content.unshift(schema.node("paragraph"));
        return schema.node(tasks ? "taskItem" : "listItem",tasks ? {checked:item.checked} : null,content);
      }));
    }
    case "table": return node("table",null,n.children.map((row,index) => schema.node("tableRow",null,row.children.map(cell =>
      schema.node(index ? "tableCell" : "tableHeader",null,[schema.node("paragraph",null,cell.children.flatMap(c => fromMarkdown(c,source,true)))])
    ))));
  }
  return [schema.node(inline ? "rawInline" : "rawBlock",{value:source.slice(n.position?.start.offset,n.position?.end.offset)},undefined,marks)];
}

export function decode(source: string): PMNode {
  const tree = markdown.parse(source);
  const blocks = sourceBlocks(source,tree);
  const nodes = blocks.map((raw,i) => {
    const ast = tree.children[i];
    const parsed = ast ? fromMarkdown(ast,source)[0]! : schema.node("paragraph");
    const node = parsed.type.create({...parsed.attrs,source:raw},parsed.content);
    originals.set(node.attrs,node);
    return node;
  });
  return schema.node("doc",null,nodes.length ? nodes : [schema.node("paragraph")]);
}

interface Ast {
  type: string; children?: Ast[]; value?: string; [key:string]:unknown;
}
function astNode(n: PMNode): Ast {
  const children = () => n.content.content.map(astNode);
  let ast: Ast;
  switch (n.type.name) {
    case "text": ast = {type:"text",value:n.text!}; break;
    case "image": ast = {type:"image",url:n.attrs.src,alt:n.attrs.alt,title:n.attrs.title}; break;
    case "rawInline": case "rawBlock": ast = {type:"html",value:n.attrs.value}; break;
    case "hardBreak": ast = {type:"break"}; break;
    case "heading": ast = {type:"heading",depth:n.attrs.level,children:children()}; break;
    case "codeBlock": ast = {type:"code",lang:n.attrs.language,value:n.textContent}; break;
    case "horizontalRule": ast = {type:"thematicBreak"}; break;
    case "orderedList": case "bulletList": case "taskList":
      ast = {type:"list",ordered:n.type.name === "orderedList",start:n.attrs.start,children:children()}; break;
    case "taskItem": case "listItem": ast = {type:"listItem",checked:n.attrs.checked,children:children()}; break;
    case "tableHeader": case "tableCell": ast = {type:"tableCell",children:children().flatMap(p => p.children ?? [])}; break;
    default: ast = {type:n.type.name,children:children()};
  }
  for (const mark of [...n.marks].reverse()) {
    if (mark.type.name === "code") ast = {type:"inlineCode",value:n.textContent};
    if (mark.type.name === "link") ast = {type:"link",url:mark.attrs.href,title:mark.attrs.title,children:[ast]};
    const type = ({bold:"strong",italic:"emphasis",strike:"delete"} as Record<string,string>)[mark.type.name];
    if (type) ast = {type,children:[ast]};
  }
  return ast;
}
export function encodeBlock(node: PMNode): string {
  const cached = serialized.get(node);
  if (cached !== undefined) return cached;
  const source = node.attrs.source;
  const original = originals.get(node.attrs) ?? (source != null ? decode(source).firstChild : null);
  const result = source != null && original?.eq(node) ? source :
    markdown.stringify({type:"root",children:[astNode(node) as RootContent]}).replace(/\n$/, "") +
    (typeof source === "string" ? source.match(/[\r\n]*$/)?.[0] ?? "" : "");
  serialized.set(node,result);
  return result;
}
export function encode(doc: PMNode): string {
  return doc.content.content.map((node,i) => {
    const raw = encodeBlock(node);
    if (i === doc.childCount-1 || /\n$/.test(raw)) return raw;
    return raw + "\n\n";
  }).join("");
}
