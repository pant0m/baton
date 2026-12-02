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
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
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
  const agents = useQuery(agentsQueryOptions(api, ws.id)),
    squads = useSquads(api, ws.id);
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
const labels = [
  "docBlockParagraph",
  "docBlockHeading",
  "docBlockBullet",
  "docBlockOrdered",
  "docBlockTasks",
  "docBlockQuote",
  "docBlockCode",
  "docBlockTable",
  "docBlockRule",
  "docBlockImage",
] as const;
export function BlockMenu({
  editor,
  from,
  to,
  term,
  active,
  image,
}: {
  editor: Editor;
  from: number;
  to: number;
  term: string;
  active: number;
  image: () => void;
}) {
  function insert(key: (typeof labels)[number]) {
    const chain = editor.chain().focus().deleteRange({ from, to });
    switch (key) {
      case "docBlockParagraph":
        chain.setParagraph().run();
        break;
      case "docBlockHeading":
        chain.setHeading({ level: 2 }).run();
        break;
      case "docBlockBullet":
        chain.toggleBulletList().run();
        break;
      case "docBlockOrdered":
        chain.toggleOrderedList().run();
        break;
      case "docBlockTasks":
        chain.toggleTaskList().run();
        break;
      case "docBlockQuote":
        chain.toggleBlockquote().run();
        break;
      case "docBlockCode":
        chain.setCodeBlock().run();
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
    }
  }
  return (
    <div
      role="listbox"
      aria-label={t("docInsertBlock")}
      className="grid max-h-60 overflow-auto rounded-control border border-divider bg-surface p-1 shadow-(--shadow-popover)"
    >
      {labels
        .filter((key) => t(key).includes(term))
        .map((key, index) => (
          <button
            type="button"
            role="option"
            aria-selected={index === active}
            key={key}
            className="cursor-pointer px-3 py-1 text-start hover:bg-surface-subtle aria-selected:bg-info-surface"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => insert(key)}
          >
            {t(key)}
          </button>
        ))}
    </div>
  );
}
