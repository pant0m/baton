import { authorsForBlocks, decode, encode, extensions, splitBlocks } from "@baton/editor";
import {
  ApiError,
  paths,
  type Agent,
  type DocComment,
  type DocDetail,
  type Member,
} from "@baton/core";
import { Avatar, Callout, Input } from "@baton/ui";
import { Editor } from "@tiptap/core";
import { Plugin, PluginKey } from "@tiptap/pm/state";
import { Decoration, type DecorationSet } from "@tiptap/pm/view";
import { createPortal } from "react-dom";
import { Suspense, lazy, useEffect, useImperativeHandle, useRef, useState, type ReactNode, type Ref } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { HtmlSandboxBlock } from "../shared/html-sandbox-block";
import { Markdown } from "../shared/markdown";
import { escapeMentionLabel } from "../shared/unified-composer-popover";

const LazyMermaidDiagram = lazy(() =>
  import("../shared/mermaid-diagram").then(({ MermaidDiagram }) => ({ default: MermaidDiagram })),
);
import {
  anchoredThreads,
  blockAuthors,
  bodyInfo,
  decorations,
  selectionAnchor,
  type SelectionAnchor,
  type BodyInfo,
  type Author,
} from "./body-decorations";
import { refreshBody } from "./refresh-body";
import type { DocumentSession } from "./document-session";
import {
  DocBlockHandle,
  convertTopLevelBlock,
  deleteTopLevelBlock,
  duplicateTopLevelBlock,
  getTopLevelBlockKind,
  insertOrFocusBlockForSlash,
  isTurnableTopLevelBlock,
  moveTopLevelBlock,
  topLevelBlockElements,
  topLevelBlockOffset,
} from "./doc-block-handle";
import {
  DocListItemHandle,
  convertListItemType,
  deleteListItem,
  directListItemElements,
  duplicateListItem,
  extractListItemText,
  moveListItem,
  resolveListItemFromElement,
  type ListKind,
} from "./doc-list-item-handle";
import { DocSelectionToolbar } from "./doc-selection-toolbar";
import { BlockMenu, MentionMenu } from "./insert-menu";
export type { BodyInfo } from "./body-decorations";

import type { connectEditor, Presence } from "./live-binding";
import { mentionTermAtCaret } from "@baton/editor/markdown-source";
import { takeLiveTicket } from "../shared/live-tickets";

export type RichBodyHandle = {
  restoreDraft: (index: number) => void;
  focus: () => void;
  drainLive: () => Promise<boolean>;
};

type Props = {
  ref?: Ref<RichBodyHandle>;
  readOnly?: boolean;
  onPresence: (presence: Presence) => void;
  onAccessCheck: () => void;
  session: DocumentSession<DocDetail>;
  shareOrigin: string;
  authors: boolean;
  userId: string;
  members: readonly Member[];
  agents: readonly Agent[];
  comments?: readonly DocComment[];
  activeThreadId?: string;
  draftAnchor?: SelectionAnchor;
  onInfo: (info: BodyInfo) => void;
  onThread: (id: string) => void;
  onClearThread?: () => void;
  onComment: (quote: SelectionAnchor) => void;
  onCreateIssue?: (snippet: string) => void;
};
type Trigger = {
  from: number;
  to: number;
  left: number;
  top: number;
  value: string;
  above?: boolean;
  kind: "comment" | "mention" | "block";
};
const key = new PluginKey<DecorationSet>("document-margin");
function editorInfo(editor: Editor, comments: readonly DocComment[]): BodyInfo {
  return { ...bodyInfo(editor.state.doc), ...anchoredThreads(editor.state.doc, comments) };
}
export function selectionToolbarPlacement(editorTop: number, selectionTop: number, selectionBottom: number) {
  const above = selectionTop >= 56;
  return { above, top: above ? selectionTop - editorTop - 8 : selectionBottom - editorTop + 8 };
}

export function RichBody(props: Props) {
  const api = useApi(),
    ws = useWorkspace();
  const latest = useRef(props);
  latest.current = props;
  const wrapper = useRef<HTMLDivElement>(null);
  const host = useRef<HTMLDivElement>(null),
    input = useRef<HTMLInputElement>(null),
    fileAttachmentInput = useRef<HTMLInputElement>(null);
  const editor = useRef<Editor>(undefined);
  const bound = useRef(false);
  const liveDrain = useRef<(() => Promise<boolean>) | undefined>(undefined);
  useImperativeHandle(props.ref, () => ({
    restoreDraft(index) {
      const { session, readOnly } = latest.current;
      const draft = session.retained[index];
      if (!draft || readOnly) return;
      if (bound.current) {
        const ed = editor.current;
        if (!ed || ed.isDestroyed) return;
        ed.view.dispatch(ed.state.tr.replaceWith(0, ed.state.doc.content.size, decode(draft.content, ed.schema).content));
        if (draft.title.trim() && draft.title !== session.draft.title) session.edit({ title: draft.title });
      } else {
        session.edit({ ...(draft.title.trim() ? { title: draft.title } : {}), content: draft.content });
      }
      session.discardRetained(index);
    },
    focus() {
      const ed = editor.current;
      if (ed && !ed.isDestroyed) {
        ed.commands.focus("start");
      }
    },
    drainLive() {
      return liveDrain.current
        ? liveDrain.current()
        : Promise.resolve(!latest.current.session.livePending);
    },
  }), []);
  const rejoin = useRef<(() => void) | undefined>(undefined);
  const shown = useRef("");
  const [trigger, setTrigger] = useState<Trigger>();
  const [hoveredBlock, setHoveredBlock] = useState<{
    index: number;
    top: number;
    hasAuthorAvatars: boolean;
  } | null>(null);
  const [blockMenuOpen, setBlockMenuOpen] = useState(false);
  const blockMenuOpenRef = useRef(false);
  blockMenuOpenRef.current = blockMenuOpen;
  const draggingBlock = useRef<number | null>(null);
  const [dropIndicator, setDropIndicator] = useState<{
    gapIndex: number;
    top: number;
  } | null>(null);
  const [hoveredListItem, setHoveredListItem] = useState<{
    listPos: number;
    listType: ListKind;
    itemIndex: number;
    top: number;
    left: number;
  } | null>(null);
  const [listItemMenuOpen, setListItemMenuOpen] = useState(false);
  const listItemMenuOpenRef = useRef(false);
  listItemMenuOpenRef.current = listItemMenuOpen;
  const draggingListItem = useRef<{ listPos: number; fromIndex: number } | null>(null);
  const [listItemDropIndicator, setListItemDropIndicator] = useState<{
    gapIndex: number;
    top: number;
    left: number;
    width: number;
  } | null>(null);
  const menu = useRef<HTMLDivElement>(null);
  const mentionSearch = useRef<HTMLInputElement>(null);
  const [active, setActive] = useState(0);
  const [error, setError] = useState<string>();
  const [portals, setPortals] = useState<Map<HTMLElement, ReactNode>>(
    new Map(),
  );
  const portal = (element: HTMLElement, child?: ReactNode) =>
    setPortals((previous) => {
      const next = new Map(previous);
      if (child == null) next.delete(element);
      else next.set(element, child);
      return next;
    });

  function menuKey(key: string) {
    if (!menu.current) return false;
    const options = menu.current.querySelectorAll<HTMLElement>('[role="option"]');
    if (key === "Escape") {
      setTrigger(undefined);
      editor.current?.view.focus();
      return true;
    }
    if (!options?.length) return false;
    const index = Array.from(options).findIndex(
      (o) => o.getAttribute("aria-selected") === "true",
    );
    if (key === "Enter") {
      options[Math.max(0, index)]?.click();
      return true;
    }
    if (key === "ArrowDown" || key === "ArrowUp") {
      setActive(
        (index + options.length + (key === "ArrowDown" ? 1 : -1)) %
          options.length,
      );
      return true;
    }
    return false;
  }

  useEffect(() => {
    const { session } = latest.current;
    const element = host.current!;
    let source = "",
      blocks: string[] = [],
      ranges: DocDetail["block_authors"],
      mappedAuthors: (Author | undefined)[] = [];
    let connection: ReturnType<typeof connectEditor> | undefined;
    const pending = new Map<symbol, number>();
    const data = (a: Author) =>
      a.type === "agent"
        ? latest.current.agents.find((x) => x.id === a.id)
        : latest.current.members.find((x) => x.userId === a.id);
    const tooltip = (a: Author) =>
      (data(a)?.name ?? a.id) + " · " + formatDateTimeShort(a.updated_at);
    const avatar = (a: Author, pos: number) =>
      Decoration.widget(
        pos,
        () => {
          const el = document.createElement("span");
          el.className = "absolute -ml-7";
          el.title = tooltip(a);
          el.dataset.authorAvatar = a.id;
          portal(
            el,
            <Avatar
              name={data(a)?.name ?? a.id}
              kind={a.type === "agent" ? "agent" : "member"}
              avatar={data(a)?.avatar}
              seed={a.id}
              size="xs"
            />,
          );
          return el;
        },
        {
          side: -1,
          key: a.id + "/" + tooltip(a),
          destroy: (el) => portal(el as HTMLElement),
        },
      );
    const build = (doc: Editor["state"]["doc"]) => {
      const p = latest.current,
        saved = p.session.base;
      if (p.authors && saved.block_authors?.length) {
        if (source !== saved.content || ranges !== saved.block_authors) {
          if (source !== saved.content) {
            source = saved.content;
            blocks = splitBlocks(source);
          }
          ranges = saved.block_authors;
          mappedAuthors = authorsForBlocks(
            saved.content,
            saved.block_authors ?? [],
          );
        }
      } else {
        ranges = undefined;
        mappedAuthors = [];
      }
      const authors = p.authors
        ? blockAuthors(doc, blocks, mappedAuthors, {
            type: "member",
            id: p.userId,
            updated_at: saved.updatedAt,
          })
        : [];
      return decorations(
        doc,
        authors,
        p.comments ?? [],
        avatar,
        tooltip,
        p.draftAnchor,
        p.activeThreadId,
      );
    };
    function updateTrigger(ed: Editor) {
      if (latest.current.readOnly) {
        setTrigger(undefined);
        return;
      }
      if (mentionSearch.current && document.activeElement === mentionSearch.current) return;
      if (menu.current && document.activeElement && menu.current.contains(document.activeElement)) return;
      const { selection } = ed.state;
      if (ed.view.composing || !ed.isFocused) {
        setTrigger(undefined);
        return;
      }
      const { from, to, $from } = selection;
      const before = $from.parent.textBetween(0, $from.parentOffset, undefined, "\uFFFC");
      const mention = mentionTermAtCaret(before);
      const term = mention ?? /(?:^|\s)\/([^\s@/]*)$/u.exec(before)?.[1];
      if (from === to && (term === undefined || $from.parent.type.spec.code)) {
        setTrigger(undefined);
        return;
      }
      const value = from === to ? term ?? "" : ed.state.doc.textBetween(from, to, "\n\n");
      if (from !== to && value.trim() === "") {
        setTrigger(undefined);
        return;
      }
      let left = 0,
        top = 0;
      let above = false;
      const isSelection = from !== to;
      if (typeof Range.prototype.getClientRects === "function") {
        const bounds = element.getBoundingClientRect();
        if (isSelection) {
          const startCoords = ed.view.coordsAtPos(from);
          const endCoords = ed.view.coordsAtPos(to);
          const midpoint = (startCoords.left + endCoords.left) / 2 - bounds.left;
          left = Math.max(0, Math.min(Math.max(0, bounds.width - 340), midpoint - 140));
          ({ top, above } = selectionToolbarPlacement(bounds.top, startCoords.top, endCoords.bottom));
        } else {
          const coords = ed.view.coordsAtPos(to);
          left = Math.max(
            0,
            Math.min(bounds.width - 160, coords.left - bounds.left),
          );
          top = coords.bottom - bounds.top;
        }
      }
      setActive(0);
      setTrigger({
        from: from === to ? from - value.length - 1 : from,
        to,
        left,
        top,
        above,
        value,
        kind: from !== to ? "comment" : mention !== undefined ? "mention" : "block",
      });
    }
    async function insertAt(
      pos: number,
      work: () => Promise<Record<string, unknown> | Record<string, unknown>[]>,
      fallback?: string,
    ) {
      const id = Symbol();
      pending.set(id, pos);
      try {
        const content = await work(),
          mapped = pending.get(id);
        if (mapped !== undefined && !ed.isDestroyed)
          ed.commands.insertContentAt(mapped, content);
      } catch (err) {
        const mapped = pending.get(id);
        if (mapped !== undefined && !ed.isDestroyed) {
          if (fallback)
            ed.commands.insertContentAt(mapped, {
              type: "text",
              text: fallback,
            });
          setError(errorMessage(err));
        }
      } finally {
        pending.delete(id);
      }
    }
    const upload = (file: File, pos: number) =>
      void insertAt(pos, async () => {
        const row = await api.uploadAttachment(file);
        return {
          type: "image",
          attrs: { src: "/api/attachments/" + row.id, alt: file.name },
        };
      });
    const uploadAttachmentFile = (file: File, pos: number) =>
      void insertAt(pos, async () => {
        const row = await api.uploadAttachment(file);
        if (file.type.startsWith("image/")) {
          return {
            type: "image",
            attrs: { src: "/api/attachments/" + row.id, alt: file.name },
          };
        }
        return [
          {
            type: "text",
            text: file.name,
            marks: [
              {
                type: "link",
                attrs: { href: "/api/attachments/" + row.id },
              },
            ],
          },
          { type: "text", text: " " },
        ];
      });
    const fileInput = input.current!;
    const attachmentInput = fileAttachmentInput.current!;
    const choose = () => {
      if (!latest.current.readOnly) {
        for (const file of fileInput.files ?? [])
          upload(file, ed.state.selection.from);
      }
      fileInput.value = "";
    };
    const chooseAttachment = () => {
      if (!latest.current.readOnly) {
        for (const file of attachmentInput.files ?? [])
          uploadAttachmentFile(file, ed.state.selection.from);
      }
      attachmentInput.value = "";
    };
    fileInput.addEventListener("change", choose);
    attachmentInput.addEventListener("change", chooseAttachment);
    const ed = new Editor({
      element,
      extensions,
      content: "",
      editable: !latest.current.readOnly,
      injectCSS: false,
      editorProps: {
        attributes: {
          role: "textbox",
          "aria-multiline": "true",
          "aria-label": t("docContentLabel"),
          class: "min-h-64 outline-none",
        },
        handleTextInput: (view, from, to, text) => {
          if (latest.current.readOnly) return false;
          // The search term belongs to this reader, including when an input
          // method delivers the trigger and the term in a single text event.
          const term = mentionTermAtCaret(text);
          if (!term || view.composing) return false;
          const at = view.state.doc.resolve(from);
          if (at.parent.type.spec.code || (text.startsWith("@") &&
              at.parentOffset && !/\s$/u.test(at.parent.textBetween(at.parentOffset - 1, at.parentOffset)))) return false;
          view.dispatch(view.state.tr.insertText(text.slice(0, -term.length), from, to));
          setTrigger(current => current?.kind === "mention" ? { ...current, value: term } : current);
          return true;
        },
        handlePaste: (view, event) => {
          if (latest.current.readOnly) return false;
          const files = Array.from(event.clipboardData?.files ?? []).filter(
            (f) => f.type.startsWith("image/"),
          );
          if (files.length) {
            files.forEach((f) => upload(f, view.state.selection.from));
            return true;
          }
          const raw = event.clipboardData?.getData("text/plain")?.trim(),
            url = raw && URL.parse(raw);
          if (
            !url ||
            ![
              location.origin,
              URL.parse(latest.current.shareOrigin)?.origin,
              URL.parse(api.baseUrl ?? "")?.origin,
            ].includes(url.origin)
          )
            return false;
          const id = url.pathname.split("/").at(-1);
          if (!id) return false;
          const type =
            url.pathname === paths.doc(ws.slug, id)
              ? "doc"
              : url.pathname === paths.issue(ws.slug, id)
                ? "issue"
                : null;
          if (!type) return false;
          if (type === "doc") {
            if (!/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(id)) return false;
            ed.commands.insertContentAt(view.state.selection.from, {
              type: "mention", attrs: { href: "mention://doc/" + id, label: "doc" },
            });
            return true;
          }
          void insertAt(
            view.state.selection.from,
            async () => {
              const row = await api.getIssue(id, { workspaceId: ws.id });
              return {
                type: "mention",
                attrs: {
                  label: row.title,
                  href: "mention://" + type + "/" + row.id,
                },
              };
            },
            raw,
          );
          return true;
        },
        handleDrop: (view, event) => {
          if (latest.current.readOnly) return false;
          const files = Array.from(event.dataTransfer?.files ?? []).filter(
            (f) => f.type.startsWith("image/"),
          );
          if (!files.length) return false;
          const pos =
            view.posAtCoords({ left: event.clientX, top: event.clientY })
              ?.pos ?? view.state.selection.from;
          files.forEach((f) => upload(f, pos));
          return true;
        },
        handleKeyDown: (view, event) => {
          if (view.composing || event.isComposing) return false;
          if (menuKey(event.key)) return true;
          if (
            !blockMenuOpenRef.current &&
            !listItemMenuOpenRef.current &&
            !event.metaKey &&
            !event.ctrlKey &&
            !event.altKey &&
            (event.key.length === 1 || event.key === "Backspace" || event.key === "Delete" || event.key === "Enter")
          ) {
            setHoveredBlock(null);
            setHoveredListItem(null);
          }
          return false;
        },
        handleScrollToSelection: () =>
          typeof Range.prototype.getClientRects !== "function",
        handleDOMEvents: {
          compositionstart: () => {
            session.compose(true);
            setTrigger(undefined);
            return false;
          },
          compositionend: () => {
            // Let ProseMirror flush the composition DOM mutations first.
            setTimeout(() => {
              if (ed.isDestroyed || !ed.view.composing) {
                session.compose(false);
                connection?.drain();
              }
            }, 0);
            return false;
          },
        },
      },
      onTransaction: ({ transaction }) => {
        if (transaction.docChanged && mentionSearch.current && mentionSearch.current === document.activeElement) {
          setTrigger(current => current?.kind === "mention" ? {
            ...current,
            from: transaction.mapping.map(current.from),
            to: transaction.mapping.map(current.to, -1),
          } : current);
        }
        if (transaction.docChanged)
          for (const [id, pos] of pending)
            pending.set(id, transaction.mapping.map(pos));
      },
      onSelectionUpdate: ({ editor }) => updateTrigger(editor),
      onUpdate: ({ editor }) => {
        shown.current = encode(editor.state.doc);
        if (!bound.current) session.edit({ content: shown.current });
        latest.current.onInfo(editorInfo(editor, latest.current.comments ?? []));
        updateTrigger(editor);
      },
    });
    editor.current = ed;
    ed.view.setProps({
      markViews: {
        link: (mark) => {
          const a = document.createElement("a");
          const href = String(mark.attrs.href);
          if (/^\/api\/attachments\/[0-9a-f-]+(?:\?download=1)?$/i.test(href)) {
            a.href = (api.baseUrl ?? "") + href.split("?")[0] + "?download=1";
            a.dataset.attachmentLink = "true";
            a.className =
              "inline-flex items-center gap-1 rounded-control border border-divider bg-surface-subtle px-1.5 py-0.5 text-caption no-underline hover:underline";
          } else if (/^(https?:|mailto:|\/[^/]|#)/i.test(href)) a.href = href;
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          return { dom: a, contentDOM: a };
        },
      },
      nodeViews: {
        ...ed.view.props.nodeViews,
        mention: (node) => {
          const el = document.createElement("span");
          portal(
            el,
            <Markdown
              source={
                "[" +
                escapeMentionLabel(node.attrs.label) +
                "](" +
                node.attrs.href +
                ")"
              }
              slug={ws.slug}
              members={latest.current.members}
              agents={latest.current.agents}
            />,
          );
          return { dom: el, destroy: () => portal(el) };
        },
        image: (node) => {
          const src = String(node.attrs.src);
          if (/^\/api\/attachments\/[0-9a-f-]+$/i.test(src)) {
            const el = document.createElement("img");
            el.src = (api.baseUrl ?? "") + src;
            el.alt = node.attrs.alt ?? "";
            el.loading = "lazy";
            return { dom: el };
          }
          const el = document.createElement("a");
          el.textContent = node.attrs.alt || src;
          if (/^https?:/i.test(src)) el.href = src;
          el.target = "_blank";
          el.rel = "noopener noreferrer";
          return { dom: el };
        },
        codeBlock: (node) => {
          const dom = document.createElement("div"),
            pre = document.createElement("pre"),
            code = document.createElement("code"),
            preview = document.createElement("div");
          pre.append(code);
          dom.append(pre, preview);
          preview.contentEditable = "false";
          const paint = (n: typeof node) => {
            if (n.attrs.language === "mermaid")
              portal(
                preview,
                <Suspense fallback={<pre className="overflow-x-auto bg-canvas p-3 font-mono text-caption text-ink"><code>{n.textContent}</code></pre>}>
                  <LazyMermaidDiagram source={n.textContent} />
                </Suspense>,
              );
            else if (["html", "htm"].includes(n.attrs.language))
              portal(preview, <HtmlSandboxBlock source={n.textContent} />);
            else if (preview.childNodes.length) portal(preview);
          };
          paint(node);
          return {
            dom,
            contentDOM: code,
            update: (n) => {
              if (n.type !== node.type) return false;
              paint(n);
              return true;
            },
            ignoreMutation: (m) => preview.contains(m.target),
            destroy: () => portal(preview),
          };
        },
      },
    });
    shown.current = session.draft.content;
    const initial = decode(shown.current, ed.schema);
    if (shown.current === session.base.content) {
      source = shown.current;
      blocks = shown.current
        ? initial.content.content.map((n) => String(n.attrs.source ?? ""))
        : [];
    }
    ed.registerPlugin(
      new Plugin({
        key,
        state: {
          init: (_, state) => build(state.doc),
          apply: (tr, previous) =>
            tr.docChanged || tr.getMeta(key) ? build(tr.doc) : previous,
        },
        props: { decorations: (state) => key.getState(state) },
      }),
    );
    ed.chain()
      .setMeta("addToHistory", false)
      .setContent(initial, { emitUpdate: false })
      .run();
    latest.current.onInfo(editorInfo(ed, latest.current.comments ?? []));
    const abort = new AbortController();
    let retry: ReturnType<typeof setTimeout>;
    // A left session can stay connected, so renewals outlive this view.
    const renew = () =>
      api.docCollabTicket(session.base.id, { workspaceId: ws.id });
    const scope = { workspaceId: ws.id, kind: "doc" as const, id: session.base.id };
    async function join() {
      if (latest.current.readOnly || abort.signal.aborted) {
        rejoin.current = () => void join();
        return;
      }
      try {
        const grant =
          takeLiveTicket(scope) ??
          (await api.docCollabTicket(session.base.id, {
            workspaceId: ws.id,
            signal: abort.signal,
          }));
        if (!grant.enabled || abort.signal.aborted || latest.current.readOnly) {
          if (latest.current.readOnly) rejoin.current = () => void join();
          return;
        }
        const { connectEditor } = await import("./live-binding");
        if (abort.signal.aborted) return;
        const url = new URL("/api/collab", location.origin);
        url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
        connection = connectEditor({
          editor: ed,
          session,
          grant,
          url: url.href,
          renew,
          publish: (presence) => latest.current.onPresence(presence),
          bound: (active) => {
            session.liveBody = bound.current = active;
          },
          ended: (reason, retrySoon) => {
            if (shown.current !== session.draft.content) {
              shown.current = session.draft.content;
              ed.chain()
                .setMeta("addToHistory", false)
                .setContent(decode(shown.current, ed.schema), {
                  emitUpdate: false,
                })
                .run();
              latest.current.onInfo(editorInfo(ed, latest.current.comments ?? []));
            }
            latest.current.onPresence({ mode: "solo", visitors: [] });
            if (reason === "rejected" || reason === "archived")
              latest.current.onAccessCheck();
            if (
              latest.current.readOnly ||
              reason === "archived" ||
              (reason === "document_limit" &&
                session.limitedBodyBytes !== undefined) ||
              (reason === "rejected" && session.rejectedLive)
            ) {
              rejoin.current = () => void join();
              return;
            }
            // Left sessions just gave up their slots; the service sees the
            // closes within a moment.
            retry = setTimeout(join, reason === "stale_epoch" ? 0 : retrySoon ? 300 : 5000);
          },
        });
        liveDrain.current = () =>
          connection
            ? connection.waitForOutboundSync()
            : Promise.resolve(!latest.current.session.livePending);
      } catch (err) {
        if (abort.signal.aborted) return;
        if (err instanceof ApiError && [401, 403, 404].includes(err.status))
          latest.current.onAccessCheck();
        else if (latest.current.readOnly) rejoin.current = () => void join();
        else retry = setTimeout(join, 5000);
      }
    }
    if (!latest.current.readOnly && session.limitedBodyBytes === undefined && !session.rejectedLive)
      void join();
    else rejoin.current = () => void join();
    return () => {
      rejoin.current = undefined;
      liveDrain.current = undefined;
      abort.abort();
      clearTimeout(retry);
      connection?.destroy();
      ed.destroy();
      editor.current = undefined;
      fileInput.removeEventListener("change", choose);
      attachmentInput.removeEventListener("change", chooseAttachment);
    };
  }, [api, ws.id, ws.slug]);
  useEffect(() => {
    const ed = editor.current,
      content = props.session.draft.content;
    if (bound.current || !ed || ed.view.composing || content === shown.current)
      return;
    shown.current = content;
    refreshBody(ed, content);
    latest.current.onInfo(editorInfo(ed, latest.current.comments ?? []));
  }, [props.session.draft.content]);
  useEffect(() => {
    const ed = editor.current;
    if (ed && !ed.view.composing) {
      ed.view.dispatch(ed.state.tr.setMeta(key, true));
      latest.current.onInfo(editorInfo(ed, latest.current.comments ?? []));
    }
  }, [
    props.authors,
    props.session.base,
    props.comments,
    props.activeThreadId,
    props.draftAnchor,
    props.members,
    props.agents,
  ]);
  useEffect(() => {
    editor.current?.setEditable(!props.readOnly, false);
    if (props.readOnly) {
      setTrigger(undefined);
      setHoveredBlock(null);
      setBlockMenuOpen(false);
      setHoveredListItem(null);
      setListItemMenuOpen(false);
    }
  }, [props.readOnly]);
  const ready = !props.readOnly && props.session.canJoinLive;
  useEffect(() => {
    if (ready && rejoin.current) {
      const join = rejoin.current;
      rejoin.current = undefined;
      join();
    }
  }, [ready]);
  function resolveBlockHover(clientY: number) {
    if (props.readOnly || blockMenuOpen || draggingBlock.current !== null || draggingListItem.current !== null) return;
    const container = wrapper.current;
    const pmRoot = host.current?.querySelector(".ProseMirror") ?? null;
    if (!container || !pmRoot) return;
    const blocks = topLevelBlockElements(pmRoot);
    if (!blocks.length) return;
    const containerRect = container.getBoundingClientRect();
    let bestIndex = -1;
    let bestTop = 0;
    let bestDistance = Infinity;
    for (let i = 0; i < blocks.length; i++) {
      const rect = blocks[i]!.getBoundingClientRect();
      if (clientY >= rect.top && clientY <= rect.bottom) {
        bestIndex = i;
        bestTop = rect.top - containerRect.top;
        bestDistance = 0;
        break;
      }
      const dist = Math.min(Math.abs(clientY - rect.top), Math.abs(clientY - rect.bottom));
      if (dist < bestDistance) {
        bestDistance = dist;
        bestIndex = i;
        bestTop = rect.top - containerRect.top;
      }
    }
    if (bestIndex < 0 || bestDistance > 48) return;
    const hasAuthorAvatars = Boolean(pmRoot.querySelector("[data-author-avatar]"));
    setHoveredBlock((prev) =>
      prev &&
      prev.index === bestIndex &&
      Math.abs(prev.top - bestTop) < 1 &&
      prev.hasAuthorAvatars === hasAuthorAvatars
        ? prev
        : { index: bestIndex, top: bestTop, hasAuthorAvatars },
    );
  }

  function resolveListItemHover(eventTarget: EventTarget | null, clientY: number) {
    if (props.readOnly || listItemMenuOpen || draggingListItem.current !== null || draggingBlock.current !== null) return;
    const el = eventTarget instanceof Element ? eventTarget : null;
    if (el?.closest("[data-list-item-handle]")) return;
    if (el?.closest("[data-block-handle]")) {
      setHoveredListItem(null);
      return;
    }
    const ed = editor.current;
    const container = wrapper.current;
    const pmRoot = host.current?.querySelector(".ProseMirror") ?? null;
    if (!ed || !container || !pmRoot) {
      setHoveredListItem(null);
      return;
    }
    let matchedLi: HTMLElement | null = null;
    const directLi = el?.closest("li");
    if (directLi instanceof HTMLElement && pmRoot.contains(directLi)) {
      matchedLi = directLi;
      // Prefer a nested list item when the pointer sits over a nested item's vertical band.
      const nested = Array.from(directLi.querySelectorAll<HTMLElement>("li"));
      for (const candidate of nested) {
        const rect = candidate.getBoundingClientRect();
        if (rect.height > 0 && clientY >= rect.top && clientY <= rect.bottom) {
          matchedLi = candidate;
        }
      }
    } else {
      const items = Array.from(pmRoot.querySelectorAll<HTMLElement>("li"));
      for (const candidate of items) {
        const rect = candidate.getBoundingClientRect();
        if (rect.height > 0 && clientY >= rect.top && clientY <= rect.bottom) {
          matchedLi = candidate;
        }
      }
    }
    if (!matchedLi) {
      setHoveredListItem(null);
      return;
    }
    const target = resolveListItemFromElement(ed.view, matchedLi);
    if (!target) {
      setHoveredListItem(null);
      return;
    }
    const containerRect = container.getBoundingClientRect();
    const liRect = matchedLi.getBoundingClientRect();
    const top = liRect.top - containerRect.top;
    const markerOffset = target.isTaskItem ? 22 : 32;
    const left = Math.max(4, liRect.left - containerRect.left - markerOffset);
    setHoveredListItem((prev) =>
      prev &&
      prev.listPos === target.listPos &&
      prev.itemIndex === target.itemIndex &&
      prev.listType === target.listType &&
      Math.abs(prev.top - top) < 1 &&
      Math.abs(prev.left - left) < 1
        ? prev
        : { listPos: target.listPos, listType: target.listType, itemIndex: target.itemIndex, top, left },
    );
  }

  function resolveListItemDropGap(
    ed: Editor,
    listPos: number,
    clientY: number,
  ): { gapIndex: number; top: number; left: number; width: number } | null {
    const container = wrapper.current;
    if (!container) return null;
    const siblings = directListItemElements(ed.view, listPos);
    if (!siblings.length) return null;
    const containerRect = container.getBoundingClientRect();
    for (let i = 0; i < siblings.length; i++) {
      const rect = siblings[i]!.getBoundingClientRect();
      const mid = (rect.top + rect.bottom) / 2;
      if (clientY < mid) {
        return {
          gapIndex: i,
          top: rect.top - containerRect.top,
          left: Math.max(0, rect.left - containerRect.left),
          width: Math.max(24, rect.width),
        };
      }
    }
    const lastRect = siblings.at(-1)!.getBoundingClientRect();
    return {
      gapIndex: siblings.length,
      top: lastRect.bottom - containerRect.top,
      left: Math.max(0, lastRect.left - containerRect.left),
      width: Math.max(24, lastRect.width),
    };
  }

  function resolveDropGap(clientY: number): { gapIndex: number; top: number } | null {
    const container = wrapper.current;
    const pmRoot = host.current?.querySelector(".ProseMirror") ?? null;
    if (!container || !pmRoot) return null;
    const blocks = topLevelBlockElements(pmRoot);
    if (!blocks.length) return null;
    const containerRect = container.getBoundingClientRect();
    for (let i = 0; i < blocks.length; i++) {
      const rect = blocks[i]!.getBoundingClientRect();
      const mid = (rect.top + rect.bottom) / 2;
      if (clientY < mid) {
        return { gapIndex: i, top: rect.top - containerRect.top };
      }
    }
    const lastRect = blocks.at(-1)!.getBoundingClientRect();
    return { gapIndex: blocks.length, top: lastRect.bottom - containerRect.top };
  }

  const ed = editor.current;
  const hoveredBlockNode =
    ed && hoveredBlock ? topLevelBlockOffset(ed.state.doc, hoveredBlock.index)?.node : undefined;
  return (
    <div
      ref={wrapper}
      className="relative min-w-0"
      onMouseMove={(event) => {
        resolveBlockHover(event.clientY);
        resolveListItemHover(event.target, event.clientY);
      }}
      onMouseLeave={() => {
        if (!blockMenuOpen && draggingBlock.current === null) {
          setHoveredBlock(null);
        }
        if (!listItemMenuOpen && draggingListItem.current === null) {
          setHoveredListItem(null);
        }
      }}
      onDragOver={(event) => {
        if (props.readOnly) return;
        if (draggingListItem.current !== null && ed) {
          event.preventDefault();
          event.dataTransfer.dropEffect = "move";
          const gap = resolveListItemDropGap(ed, draggingListItem.current.listPos, event.clientY);
          if (gap) setListItemDropIndicator(gap);
          return;
        }
        if (draggingBlock.current === null) return;
        event.preventDefault();
        event.dataTransfer.dropEffect = "move";
        const gap = resolveDropGap(event.clientY);
        if (gap) setDropIndicator(gap);
      }}
      onDrop={(event) => {
        if (props.readOnly || !ed) return;
        if (draggingListItem.current !== null) {
          event.preventDefault();
          event.stopPropagation();
          const { listPos, fromIndex } = draggingListItem.current;
          const gap = resolveListItemDropGap(ed, listPos, event.clientY);
          draggingListItem.current = null;
          setListItemDropIndicator(null);
          setHoveredListItem(null);
          if (gap) {
            moveListItem(ed, listPos, fromIndex, gap.gapIndex);
          }
          return;
        }
        if (draggingBlock.current === null) return;
        event.preventDefault();
        event.stopPropagation();
        const fromIndex = draggingBlock.current;
        const gap = resolveDropGap(event.clientY);
        draggingBlock.current = null;
        setDropIndicator(null);
        if (gap) {
          moveTopLevelBlock(ed, fromIndex, gap.gapIndex);
        }
      }}
    >
      {!props.readOnly && hoveredBlock && ed && hoveredBlockNode && (
        <DocBlockHandle
          blockIndex={hoveredBlock.index}
          top={hoveredBlock.top}
          hasAuthorAvatars={hoveredBlock.hasAuthorAvatars}
          turnable={isTurnableTopLevelBlock(hoveredBlockNode)}
          currentKind={getTopLevelBlockKind(hoveredBlockNode)}
          menuOpen={blockMenuOpen}
          onAddBelow={() => {
            setBlockMenuOpen(false);
            setListItemMenuOpen(false);
            const isAlreadyEmptyParagraph =
              hoveredBlockNode.type.name === "paragraph" &&
              hoveredBlockNode.childCount === 0 &&
              hoveredBlockNode.textContent.length === 0;
            const cursorPos = insertOrFocusBlockForSlash(ed, hoveredBlock.index);
            if (cursorPos !== null) {
              setActive(0);
              setTrigger({
                from: cursorPos,
                to: cursorPos,
                left: 0,
                top: isAlreadyEmptyParagraph ? hoveredBlock.top + 24 : hoveredBlock.top + 32,
                value: "",
                kind: "block",
              });
            }
          }}
          onToggleMenu={() => {
            setListItemMenuOpen(false);
            setBlockMenuOpen((open) => !open);
          }}
          onCloseMenu={() => setBlockMenuOpen(false)}
          onConvert={(target) => {
            convertTopLevelBlock(ed, hoveredBlock.index, target);
            setBlockMenuOpen(false);
            setHoveredListItem(null);
          }}
          onDuplicate={() => {
            duplicateTopLevelBlock(ed, hoveredBlock.index);
            setBlockMenuOpen(false);
          }}
          onDelete={() => {
            deleteTopLevelBlock(ed, hoveredBlock.index);
            setBlockMenuOpen(false);
            setHoveredBlock(null);
            setHoveredListItem(null);
          }}
          onDragStart={(index) => {
            draggingBlock.current = index;
            setBlockMenuOpen(false);
            setListItemMenuOpen(false);
            setHoveredListItem(null);
          }}
          onDragEnd={() => {
            draggingBlock.current = null;
            setDropIndicator(null);
          }}
        />
      )}
      {!props.readOnly && hoveredListItem && ed && (
        <DocListItemHandle
          listPos={hoveredListItem.listPos}
          itemIndex={hoveredListItem.itemIndex}
          listType={hoveredListItem.listType}
          top={hoveredListItem.top}
          left={hoveredListItem.left}
          menuOpen={listItemMenuOpen}
          onToggleMenu={() => {
            setBlockMenuOpen(false);
            setListItemMenuOpen((open) => !open);
          }}
          onCloseMenu={() => setListItemMenuOpen(false)}
          onConvert={(target) => {
            convertListItemType(ed, hoveredListItem.listPos, hoveredListItem.itemIndex, target);
            setListItemMenuOpen(false);
            setHoveredListItem(null);
          }}
          onCreateIssue={
            props.onCreateIssue
              ? () => {
                  const text = extractListItemText(ed, hoveredListItem.listPos, hoveredListItem.itemIndex);
                  setListItemMenuOpen(false);
                  setHoveredListItem(null);
                  if (text) props.onCreateIssue?.(text);
                }
              : undefined
          }
          onDuplicate={() => {
            duplicateListItem(ed, hoveredListItem.listPos, hoveredListItem.itemIndex);
            setListItemMenuOpen(false);
            setHoveredListItem(null);
          }}
          onDelete={() => {
            deleteListItem(ed, hoveredListItem.listPos, hoveredListItem.itemIndex);
            setListItemMenuOpen(false);
            setHoveredListItem(null);
          }}
          onDragStart={(listPos, fromIndex) => {
            draggingListItem.current = { listPos, fromIndex };
            setListItemMenuOpen(false);
            setBlockMenuOpen(false);
          }}
          onDragEnd={() => {
            draggingListItem.current = null;
            setListItemDropIndicator(null);
          }}
        />
      )}
      {dropIndicator && (
        <div
          aria-hidden="true"
          data-block-drop-indicator={dropIndicator.gapIndex}
          className="pointer-events-none absolute right-0 left-0 z-20 h-0.5 rounded-full bg-action"
          style={{ top: Math.max(0, dropIndicator.top) }}
        />
      )}
      {listItemDropIndicator && (
        <div
          aria-hidden="true"
          data-list-item-drop-indicator={listItemDropIndicator.gapIndex}
          className="pointer-events-none absolute z-20 h-0.5 rounded-full bg-action"
          style={{
            top: Math.max(0, listItemDropIndicator.top),
            left: listItemDropIndicator.left,
            width: listItemDropIndicator.width,
          }}
        />
      )}
      <div
        ref={host}
        onClick={(event) => {
          const thread = (event.target as Element)
            .closest("[data-thread]")
            ?.getAttribute("data-thread");
          if (thread) props.onThread(thread);
          else if (props.activeThreadId) props.onClearThread?.();
        }}
        className="[&_.ProseMirror-yjs-cursor]:relative [&_.ProseMirror-yjs-cursor]:border-l-2 [&_.ProseMirror-yjs-cursor>div]:absolute [&_.ProseMirror-yjs-cursor>div]:bottom-full [&_.ProseMirror-yjs-cursor>div]:left-0 [&_.ProseMirror-yjs-cursor>div]:whitespace-nowrap [&_.ProseMirror-yjs-cursor>div]:rounded [&_.ProseMirror-yjs-cursor>div]:px-1 [&_.ProseMirror-yjs-cursor>div]:text-xs [&_.ProseMirror-yjs-cursor>div]:text-white wrap-anywhere [&_.ProseMirror>*]:py-1 [&_h1]:text-title [&_h2]:text-heading [&_h1]:font-semibold [&_h2]:font-semibold [&_h3]:font-semibold [&_ul]:list-disc [&_ul[data-type=taskList]]:list-none [&_ol]:list-decimal [&_li]:ml-9 [&_blockquote]:border-l-2 [&_blockquote]:pl-3 [&_pre]:overflow-auto [&_pre]:bg-surface-subtle [&_pre]:p-3 [&_td]:border [&_th]:border [&_td]:p-1 [&_th]:p-1 [&_img]:max-h-96 [&_a]:text-action [&_mark]:rounded-[0.1875rem] [&_mark]:bg-warning-surface [&_mark]:px-0.5 [&_mark]:text-inherit [&_[data-mention-kind]]:inline-flex [&_span[contenteditable=false]_div]:inline [&_span[contenteditable=false]_p]:inline"
      />
      <input ref={input} type="file" accept="image/*" hidden multiple />
      <input
        ref={fileAttachmentInput}
        type="file"
        data-file-upload="attachment"
        hidden
        multiple
      />
      {Array.from(portals, ([el, child]) => createPortal(child, el))}
      {error && (
        <Callout tone="warning" role="alert">
          {error}
        </Callout>
      )}
      {trigger && ed && (
        <div
          ref={menu}
          className={
            trigger.kind === "comment"
              ? `absolute z-20 w-max max-w-full ${trigger.above ? "-translate-y-full" : ""}`
              : "absolute z-20 w-52 max-w-full"
          }
          style={{ left: trigger.left, top: trigger.top }}
        >
          {trigger.kind === "comment" ? (
            <DocSelectionToolbar
              editor={ed}
              from={trigger.from}
              to={trigger.to}
              onClose={() => setTrigger(undefined)}
              onComment={() => {
                props.onComment(
                  selectionAnchor(ed.state.doc, trigger.from, trigger.to),
                );
                ed.commands.setTextSelection(trigger.to);
                setTrigger(undefined);
              }}
              onCreateIssue={
                props.onCreateIssue
                  ? () => {
                      const snippet = ed.state.doc.textBetween(trigger.from, trigger.to, "\n\n").trim();
                      setTrigger(undefined);
                      if (snippet) props.onCreateIssue?.(snippet);
                    }
                  : undefined
              }
            />
          ) : trigger.kind === "mention" ? (
            <>
            <Input ref={mentionSearch} autoFocus aria-label={t("docMentionSearch")}
              value={trigger.value}
              onChange={event => {
                setActive(0);
                setTrigger({ ...trigger, value: event.currentTarget.value });
              }}
              onKeyDown={event => {
                if (!event.nativeEvent.isComposing && menuKey(event.key)) event.preventDefault();
              }}
              onBlur={() => setTrigger(undefined)}
            />
            <MentionMenu
              active={active}
              term={trigger.value}
              members={props.members}
              select={(o) => {
                ed.commands.insertContentAt({ from: trigger.from, to: trigger.to }, [
                    {
                      type: "mention",
                      attrs: {
                        href: "mention://" + o.type + "/" + o.id,
                        label:
                          o.type === "doc" ? "doc" : "@" + (o.insertLabel ?? o.name),
                      },
                    },
                    { type: "text", text: " " },
                  ]);
                ed.view.focus();
                setTrigger(undefined);
              }}
            />
            </>
          ) : (
            <BlockMenu
              active={active}
              onHover={setActive}
              editor={ed}
              {...trigger}
              term={trigger.value}
              image={() => input.current?.click()}
              file={() => fileAttachmentInput.current?.click()}
              onDone={() => setTrigger(undefined)}
            />
          )}
        </div>
      )}
    </div>
  );
}
