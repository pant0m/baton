import {
  docsQueryOptions,
  agentsQueryOptions,
  issueSearchQueryOptions,
  projectsQueryOptions,
  workflowsQueryOptions,
  useSquads,
  type Member,
} from "@baton/core";
import type { Editor } from "@tiptap/core";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import {
  UnifiedComposerPopover,
  type UnifiedMentionOption,
} from "../shared/unified-composer-popover";

export function MentionMenu({
  term,
  active,
  members,
  select,
}: {
  term: string;
  active: number;
  members: readonly Member[];
  select: (option: UnifiedMentionOption) => void;
}) {
  const api = useApi(),
    ws = useWorkspace();
  const guest = useIsGuest();
  const agents = useQuery({ ...agentsQueryOptions(api, ws.id), enabled: !guest }),
    squads = useSquads(api, ws.id, { enabled: !guest });
  const docs = useQuery(docsQueryOptions(api, ws.id)),
    projects = useQuery(projectsQueryOptions(api, ws.id));
  const workflows = useQuery(workflowsQueryOptions(api, ws.id)),
    issues = useQuery(issueSearchQueryOptions(api, ws.id, term, 8));
  const options: UnifiedMentionOption[] = [
    ...members.map((m) => ({
      type: "member" as const,
      id: m.userId,
      name: m.name,
      avatar: m.avatar,
    })),
    ...(agents.data?.agents ?? [])
      .filter((a) => !a.archivedAt)
      .map((a) => ({
        type: "agent" as const,
        id: a.id,
        name: a.name,
        avatar: a.avatar,
      })),
    ...(squads.data?.squads ?? [])
      .filter((a) => !a.archivedAt)
      .map((a) => ({ type: "squad" as const, id: a.id, name: a.name })),
    ...(docs.data?.docs ?? [])
      .filter((a) => !a.archivedAt)
      .map((a) => ({ type: "doc" as const, id: a.id, name: a.title })),
    ...(projects.data?.projects ?? []).map((a) => ({
      type: "project" as const,
      id: a.id,
      name: a.name,
    })),
    ...(workflows.data?.workflows ?? []).map((a) => ({
      type: "workflow" as const,
      id: a.id,
      name: a.name,
    })),
    ...(issues.data?.issues ?? []).map((a) => ({
      type: "issue" as const,
      id: a.id,
      name: a.title,
      secondary: a.identifier,
      insertLabel: a.identifier + " " + a.title,
    })),
  ];
  return (
    <UnifiedComposerPopover
      mode="mention"
      id="document-mentions"
      activeIndex={active}
      options={options.filter((o) =>
        (o.name + " " + (o.secondary ?? ""))
          .toLowerCase()
          .includes(term.toLowerCase()),
      )}
      onSelect={select}
    />
  );
}
type BlockItem = {
  key:
    | "docBlockParagraph"
    | "docBlockHeading1"
    | "docBlockHeading"
    | "docBlockHeading3"
    | "docBlockBullet"
    | "docBlockOrdered"
    | "docBlockTasks"
    | "docBlockQuote"
    | "docBlockCode"
    | "docBlockMermaid"
    | "docBlockTable"
    | "docBlockRule"
    | "docBlockImage"
    | "docBlockFile";
  hint: string;
  aliases: readonly string[];
};

export const SLASH_BLOCK_ITEMS: readonly BlockItem[] = [
  { key: "docBlockParagraph", hint: "p", aliases: ["p", "text", "paragraph", "body", "normal"] },
  { key: "docBlockHeading1", hint: "#", aliases: ["h1", "heading1", "heading 1", "title", "#"] },
  { key: "docBlockHeading", hint: "##", aliases: ["h2", "heading2", "heading 2", "##"] },
  { key: "docBlockHeading3", hint: "###", aliases: ["h3", "heading3", "heading 3", "###"] },
  { key: "docBlockBullet", hint: "-", aliases: ["ul", "bullet", "list", "unordered", "-"] },
  { key: "docBlockOrdered", hint: "1.", aliases: ["ol", "ordered", "number", "numbered", "1."] },
  { key: "docBlockTasks", hint: "[ ]", aliases: ["todo", "task", "checkbox", "checklist", "[]", "[ ]"] },
  { key: "docBlockQuote", hint: ">", aliases: ["quote", "blockquote", ">"] },
  { key: "docBlockCode", hint: "```", aliases: ["code", "codeblock", "pre", "```"] },
  { key: "docBlockMermaid", hint: "mermaid", aliases: ["mermaid", "diagram", "flowchart", "chart"] },
  { key: "docBlockTable", hint: "table", aliases: ["table", "grid"] },
  { key: "docBlockRule", hint: "---", aliases: ["hr", "divider", "rule", "line", "---"] },
  { key: "docBlockImage", hint: "img", aliases: ["image", "img", "photo", "picture"] },
  { key: "docBlockFile", hint: "file", aliases: ["file", "attachment", "upload", "pdf"] },
];

// Static ASCII pinyin syllables and initials for localized Chinese slash-menu items;
// matched by prefix so cross-syllable substrings (e.g. "ul" inside "youxuliebiao") never collide.
export const SLASH_BLOCK_PINYIN_ALIASES: Record<BlockItem["key"], readonly string[]> = {
  docBlockParagraph: ["zhengwen", "zw", "duanluo", "dl", "wenben", "wb"],
  docBlockHeading1: ["biaoti", "biaoti1", "bt", "bt1", "yijibiaoti", "yjbt"],
  docBlockHeading: ["biaoti", "biaoti2", "bt", "bt2", "erjibiaoti", "ejbt"],
  docBlockHeading3: ["biaoti", "biaoti3", "bt", "bt3", "sanjibiaoti", "sjbt"],
  docBlockBullet: ["wuxuliebiao", "wxlb", "liebiao", "lb"],
  docBlockOrdered: ["youxuliebiao", "yxlb", "liebiao", "lb"],
  docBlockTasks: ["daibanliebiao", "dblb", "daiban", "db", "renwuliebiao", "rwlb", "liebiao", "lb"],
  docBlockQuote: ["yinyong", "yy"],
  docBlockCode: ["daimakuai", "dmk", "daima", "dm"],
  docBlockMermaid: ["tubiao", "tb", "liuchengtu", "lct", "mermaidtubiao", "mtb"],
  docBlockTable: ["biaoge", "bg"],
  docBlockRule: ["fengexian", "fgx", "fenge", "fg"],
  docBlockImage: ["tupian", "tp"],
  docBlockFile: ["wenjian", "wj", "fujian", "fj"],
};

export function matchesSlashBlockItem(item: BlockItem, term: string): boolean {
  const query = term.trim().toLowerCase();
  if (!query) return true;
  if (t(item.key).toLowerCase().includes(query)) return true;
  if (item.aliases.some((alias) => alias.includes(query))) return true;
  const compact = query.replace(/\s+/g, "");
  return SLASH_BLOCK_PINYIN_ALIASES[item.key].some((pinyin) => pinyin.startsWith(compact));
}

export function BlockMenu({
  editor,
  from,
  to,
  term,
  active,
  onHover,
  image,
  file,
  onDone,
}: {
  editor: Editor;
  from: number;
  to: number;
  term: string;
  active: number;
  onHover?: (index: number) => void;
  image: () => void;
  file: () => void;
  onDone?: () => void;
}) {
  const listRef = useRef<HTMLDivElement>(null);
  const filtered = SLASH_BLOCK_ITEMS.filter((item) =>
    matchesSlashBlockItem(item, term),
  );
  const clampedActive = filtered.length > 0 ? Math.max(0, Math.min(active, filtered.length - 1)) : -1;

  useEffect(() => {
    if (clampedActive < 0 || !listRef.current) return;
    const option = listRef.current.querySelectorAll<HTMLElement>('[role="option"]')[clampedActive];
    option?.scrollIntoView?.({ block: "nearest" });
  }, [clampedActive, term]);

  if (filtered.length === 0) return null;

  function insert(key: BlockItem["key"]) {
    const chain = editor
      .chain()
      .focus(null, { scrollIntoView: false })
      .deleteRange({ from, to });
    switch (key) {
      case "docBlockParagraph":
        chain.clearNodes().setParagraph().run();
        break;
      case "docBlockHeading1":
        chain.clearNodes().setHeading({ level: 1 }).run();
        break;
      case "docBlockHeading":
        chain.clearNodes().setHeading({ level: 2 }).run();
        break;
      case "docBlockHeading3":
        chain.clearNodes().setHeading({ level: 3 }).run();
        break;
      case "docBlockBullet":
        chain.clearNodes().toggleBulletList().run();
        break;
      case "docBlockOrdered":
        chain.clearNodes().toggleOrderedList().run();
        break;
      case "docBlockTasks":
        chain.clearNodes().toggleTaskList().run();
        break;
      case "docBlockQuote":
        chain.clearNodes().toggleBlockquote().run();
        break;
      case "docBlockCode":
        chain.clearNodes().setCodeBlock().run();
        break;
      case "docBlockMermaid":
        chain
          .clearNodes()
          .setCodeBlock({ language: "mermaid" })
          .insertContent("flowchart TD\n  A --> B")
          .run();
        break;
      case "docBlockTable":
        chain.insertTable({ rows: 2, cols: 2, withHeaderRow: true }).run();
        break;
      case "docBlockRule":
        chain.setHorizontalRule().run();
        break;
      case "docBlockImage":
        chain.run();
        image();
        break;
      case "docBlockFile":
        chain.run();
        file();
        break;
    }
    onDone?.();
  }
  return (
    <div
      ref={listRef}
      role="listbox"
      aria-label={t("docInsertBlock")}
      className="grid max-h-64 overflow-auto rounded-control border border-divider bg-surface p-1 shadow-(--shadow-popover)"
    >
      {filtered.map((item, index) => (
        <button
          type="button"
          role="option"
          aria-label={t(item.key)}
          aria-selected={index === clampedActive}
          key={item.key}
          className="flex cursor-pointer items-center justify-between gap-2 rounded-control px-2.5 py-1 text-start text-caption hover:bg-surface-subtle aria-selected:bg-info-surface"
          onMouseEnter={() => onHover?.(index)}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => insert(item.key)}
        >
          <span>{t(item.key)}</span>
          <span aria-hidden="true" className="font-mono text-dense text-muted">
            {item.hint}
          </span>
        </button>
      ))}
    </div>
  );
}
