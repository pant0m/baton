import { docsQueryOptions, type IssueDetail, type Member } from "@baton/core";
import { mentionTermAtCaret } from "@baton/editor/markdown-source";
import { authorColor, decode, encode, extensions } from "@baton/editor";
import { Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { Editor } from "@tiptap/core";
import { history } from "@tiptap/pm/history";
import { keymap } from "@tiptap/pm/keymap";
import { Plugin } from "@tiptap/pm/state";
import { defaultCursorBuilder, redo, undo, yCursorPlugin, ySyncPlugin, yUndoPlugin } from "@tiptap/y-tiptap";
import { useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import {
  isVisitor, openLiveSession, releaseLiveSession, TERMINAL_REASONS, yieldWarmSessions, type EnabledGrant,
} from "../shared/live-sessions";
import {
  groupMentionOptions, UnifiedComposerPopover, type MentionEntityType, type UnifiedMentionOption,
} from "../shared/unified-composer-popover";
import { CommentSelectionBubble, useOptionalAnnotationTray } from "./comment-annotations";
import { attachmentContent, mentionContent } from "./live-description-content";
import { setLiveDescriptionVisitors } from "./live-description-presence";

const MENTION_ORDER: readonly MentionEntityType[] = ["member", "doc"];
/** How long a joined session may stay disconnected before solo editing takes over. */
const DISCONNECT_MS = 8000;

type Trigger = { from: number; to: number; term: string; top: number; left: number };

export default function LiveDescription({ issue, grant, members, apiBase, onEnded, onUnsynced, onSaved }: {
  issue: IssueDetail;
  grant: EnabledGrant;
  members: readonly Member[];
  membersReady: boolean;
  membersTruncated?: boolean;
  apiBase: string;
  onUnsynced?: (markdown: string, revision: number) => void;
  onSaved?: () => void;
  /** The session ended; `draft` holds local text the session had not saved. */
  /** `retrySoon` is set when a join can be retried right away. */
  onEnded: (reason: string, draft?: string, retrySoon?: boolean) => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const tray = useOptionalAnnotationTray();
  const listId = useId();
  const host = useRef<HTMLDivElement>(null);
  const editor = useRef<Editor>(null);
  const [trigger, setTrigger] = useState<Trigger>();
  const [active, setActive] = useState(0);
  const [error, setError] = useState<string>();
  const [selectedQuote, setSelectedQuote] = useState<string | null>(null);
  const latest = useRef({ onEnded, onUnsynced, onSaved, apiBase, description: issue.description, revision: issue.descriptionRevision });
  latest.current = { onEnded, onUnsynced, onSaved, apiBase, description: issue.description, revision: issue.descriptionRevision };

  const docs = useQuery({ ...docsQueryOptions(api, workspaceId), enabled: !!trigger });
  const options: UnifiedMentionOption[] = [];
  if (trigger) {
    const term = trigger.term.toLowerCase();
    for (const member of members)
      if (member.name.toLowerCase().includes(term))
        options.push({ type: "member", id: member.userId, name: member.name, avatar: member.avatar });
    for (const doc of docs.data?.docs ?? [])
      if (!doc.archivedAt && doc.title.toLowerCase().includes(term))
        options.push({ type: "doc", id: doc.id, name: doc.title });
  }
  const suggestions = groupMentionOptions(options, MENTION_ORDER).flat;
  const activeIndex = Math.min(active, suggestions.length - 1);
  const menu = useRef<{ open: boolean; count: number; select: (index: number) => void }>({ open: false, count: 0, select: () => {} });
  menu.current = {
    open: suggestions.length > 0,
    count: suggestions.length,
    select: index => {
      const option = suggestions[index];
      const ed = editor.current;
      if (!option || !trigger || !ed) return;
      ed.chain().focus().insertContentAt({ from: trigger.from, to: trigger.to },
        [mentionContent(option), { type: "text", text: " " }]).run();
      setTrigger(undefined);
    },
  };

  useEffect(() => {
    const element = host.current!;
    const pending = new Map<symbol, number>();
    let bound = false, ended = false;
    let deadline: ReturnType<typeof setTimeout> | undefined;

    let savedLocalDraft = false;
    function trackDraft(ed: Editor) {
      if (!bound || ended) return;
      if (!live.provider.synced || live.provider.unsyncedChanges > 0) {
        latest.current.onUnsynced?.(encode(ed.state.doc), latest.current.revision);
        savedLocalDraft = true;
      } else if (savedLocalDraft) {
        latest.current.onSaved?.();
        savedLocalDraft = false;
      }
    }

    function findTrigger(ed: Editor): Trigger | undefined {
      const { empty, from, $from } = ed.state.selection;
      if (!empty || !ed.isEditable || $from.parent.type.spec.code) return;
      const before = $from.parent.textBetween(0, $from.parentOffset, undefined, "￼");
      const term = mentionTermAtCaret(before);
      if (term === undefined) return;
      let top = 0, left = 0;
      try {
        const caret = ed.view.coordsAtPos(from), box = element.getBoundingClientRect();
        top = caret.bottom - box.top;
        left = caret.left - box.left;
      } catch {
        // Layout is unavailable outside a browser; the menu opens at the start.
      }
      return { from: from - term.length - 1, to: from, term, top, left };
    }
    const updateTrigger = (ed: Editor) => {
      const next = findTrigger(ed);
      setTrigger(next);
      if (!next) setActive(0);
    };

    async function upload(file: File, pos: number) {
      const key = Symbol();
      pending.set(key, pos);
      try {
        const row = await api.uploadAttachment(file);
        const at = pending.get(key);
        if (at !== undefined && !ed.isDestroyed) ed.commands.insertContentAt(at, attachmentContent(file, row.id));
      } catch (cause) {
        setError(errorMessage(cause));
      } finally {
        pending.delete(key);
      }
    }
    const uploadAll = (files: readonly File[], pos: number) => {
      if (!bound || !files.length) return false;
      setError(undefined);
      for (const file of files) void upload(file, pos);
      return true;
    };

    const ed = new Editor({
      element,
      extensions,
      content: "",
      editable: false,
      injectCSS: false,
      editorProps: {
        attributes: {
          role: "textbox",
          "aria-multiline": "true",
          "aria-label": t("issueDescription"),
          class: "min-h-16 outline-none",
        },
        handleKeyDown: (view, event) => {
          if (view.composing || event.isComposing || !menu.current.open) return false;
          if (event.key === "ArrowDown" || event.key === "ArrowUp") {
            const step = event.key === "ArrowDown" ? 1 : -1;
            setActive(index => (index + step + menu.current.count) % menu.current.count);
            return true;
          }
          if (event.key === "Enter" || event.key === "Tab") {
            setActive(index => {
              menu.current.select(index);
              return 0;
            });
            return true;
          }
          if (event.key === "Escape") {
            setTrigger(undefined);
            return true;
          }
          return false;
        },
        handlePaste: (view, event) => uploadAll(Array.from(event.clipboardData?.files ?? []), view.state.selection.from),
        handleDrop: (view, event) => {
          const files = Array.from(event.dataTransfer?.files ?? []);
          const pos = view.posAtCoords({ left: event.clientX, top: event.clientY })?.pos ?? view.state.selection.from;
          return uploadAll(files, pos);
        },
        handleDOMEvents: {
          compositionstart: () => {
            setTrigger(undefined);
            return false;
          },
          compositionend: () => {
            // Let ProseMirror flush the composition DOM mutations first.
            setTimeout(() => {
              if (!ed.isDestroyed && !ed.view.composing) live.provider.drain();
            }, 0);
            return false;
          },
        },
      },
      onTransaction: ({ transaction }) => {
        if (transaction.docChanged)
          for (const [key, pos] of pending) pending.set(key, transaction.mapping.map(pos));
      },
      onSelectionUpdate: ({ editor }) => {
        updateTrigger(editor);
        trackDraft(editor);
      },
      onUpdate: ({ editor }) => updateTrigger(editor),
    });
    editor.current = ed;
    ed.chain().setMeta("addToHistory", false)
      .setContent(decode(latest.current.description, ed.schema), { emitUpdate: false }).run();
    ed.view.setProps({
      nodeViews: {
        ...ed.view.props.nodeViews,
        image: node => {
          const src = String(node.attrs.src);
          const el = document.createElement("img");
          el.src = /^\/api\/attachments\/[0-9a-f-]+$/i.test(src) ? latest.current.apiBase + src : src;
          el.alt = node.attrs.alt ?? "";
          el.loading = "lazy";
          return { dom: el };
        },
      },
    });

    const url = new URL("/api/collab", location.origin);
    url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
    const live = openLiveSession({
      url: url.href,
      scope: { workspaceId, kind: "issue", id: issue.id },
      grant,
      renew: () => api.issueCollabTicket(issue.id, { workspaceId }),
    });
    const soloPlugins = ed.state.plugins;

    function bind() {
      if (bound || ended || !live.provider.synced || ed.isDestroyed) return;
      bound = true;
      const undoKeys = keymap({
        "Mod-z": state => {
          undo(state);
          return true;
        },
        "Mod-y": state => {
          redo(state);
          return true;
        },
        "Shift-Mod-z": state => {
          redo(state);
          return true;
        },
      });
      const nativeHistory = new Plugin({
        props: {
          handleDOMEvents: {
            beforeinput: (view, event) => {
              if (event.inputType !== "historyUndo" && event.inputType !== "historyRedo") return false;
              event.preventDefault();
              (event.inputType === "historyUndo" ? undo : redo)(view.state);
              return true;
            },
          },
        },
      });
      const soloHistory = history().spec.key;
      ed.view.updateState(ed.state.reconfigure({ plugins: [
        undoKeys,
        nativeHistory,
        ySyncPlugin(live.document.getXmlFragment("body")),
        yUndoPlugin(),
        yCursorPlugin(live.provider.awareness!, {
          awarenessStateFilter: (ours, theirs, state) => ours !== theirs && isVisitor(state.user),
          cursorBuilder: user => defaultCursorBuilder({ ...user, color: authorColor(String(user.id)) }),
          selectionBuilder: user => ({
            style: "background-color: color-mix(in srgb, " + authorColor(String(user.id)) + " 30%, transparent)",
          }),
        }),
        ...soloPlugins.filter(plugin => plugin.spec.key !== soloHistory),
      ] }));
      ed.setEditable(true);
    }

    function end(reason: string) {
      if (ended) return;
      ended = true;
      clearTimeout(deadline);
      const draft = bound && (savedLocalDraft || live.provider.unsyncedChanges > 0) ? encode(ed.state.doc) : undefined;
      setLiveDescriptionVisitors(issue.id, undefined);
      releaseLiveSession(live, false);
      latest.current.onEnded(reason, draft, yieldWarmSessions(reason));
    }

    live.setHandlers({
      onSynced: state => {
        if (!state) return;
        clearTimeout(deadline);
        deadline = undefined;
        bind();
        trackDraft(ed);
      },
      onUnsyncedChanges: count => {
        if (count === 0 && live.provider.synced && savedLocalDraft) {
          latest.current.onSaved?.();
          savedLocalDraft = false;
        }
      },
      onClose: event => {
        if (event.code === 1009) end("document_limit");
        else if (TERMINAL_REASONS.includes(event.reason)) end(event.reason);
        else if (bound) deadline ??= setTimeout(() => end("disconnected"), DISCONNECT_MS);
      },
      onAuthenticationFailed: reason => end(reason),
      onRefused: reason => end(reason),
      onAwarenessChange: visitors => {
        if (!ended) setLiveDescriptionVisitors(issue.id, visitors);
      },
    });
    live.provider.composing = () => ed.view.composing;
    if (live.provider.synced) queueMicrotask(bind);
    else deadline = setTimeout(() => end("sync_timeout"), DISCONNECT_MS);

    return () => {
      clearTimeout(deadline);
      if (!ended) {
        ended = true;
        setLiveDescriptionVisitors(issue.id, undefined);
        // A left description stays connected for a quick return.
        releaseLiveSession(live, true);
      }
      ed.destroy();
      editor.current = null;
    };
    // The session follows the issue and the grant's epoch; a renewed ticket for the same epoch keeps it.
  }, [api, workspaceId, issue.id, grant.epoch]);

  function handleMouseUp() {
    const container = host.current;
    const selection = typeof window.getSelection === "function" ? window.getSelection() : null;
    if (!tray || !container || !selection || selection.isCollapsed) return;
    const text = selection.toString().trim();
    if (text && container.contains(selection.anchorNode) && container.contains(selection.focusNode)) setSelectedQuote(text);
  }

  return (
    <div className="relative grid gap-2">
      <div
        ref={host}
        onMouseUp={handleMouseUp}
        className="min-w-0 cursor-text wrap-anywhere text-body [&_.ProseMirror-yjs-cursor]:relative [&_.ProseMirror-yjs-cursor]:border-l-2 [&_.ProseMirror-yjs-cursor>div]:absolute [&_.ProseMirror-yjs-cursor>div]:bottom-full [&_.ProseMirror-yjs-cursor>div]:left-0 [&_.ProseMirror-yjs-cursor>div]:whitespace-nowrap [&_.ProseMirror-yjs-cursor>div]:rounded [&_.ProseMirror-yjs-cursor>div]:px-1 [&_.ProseMirror-yjs-cursor>div]:text-xs [&_.ProseMirror-yjs-cursor>div]:text-white [&_.ProseMirror>*]:py-0.5 [&_h1]:text-title [&_h2]:text-heading [&_h1]:font-semibold [&_h2]:font-semibold [&_h3]:font-semibold [&_ul]:list-disc [&_ol]:list-decimal [&_li]:ml-5 [&_blockquote]:border-l-2 [&_blockquote]:pl-3 [&_pre]:overflow-auto [&_pre]:bg-surface-subtle [&_pre]:p-3 [&_td]:border [&_th]:border [&_td]:p-1 [&_th]:p-1 [&_img]:max-h-96 [&_a]:text-action [&_[data-mention-kind]]:text-action"
      />
      {trigger && suggestions.length > 0 && (
        <div className="absolute z-20 w-72" style={{ top: trigger.top, left: trigger.left }}>
          <div className="relative">
            <UnifiedComposerPopover
              mode="mention"
              id={listId}
              options={suggestions}
              activeIndex={activeIndex}
              onSelect={option => menu.current.select(suggestions.indexOf(option))}
              groupOrder={MENTION_ORDER}
              placement="below"
            />
          </div>
        </div>
      )}
      {error && <Callout tone="warning" role="alert">{error}</Callout>}
      {selectedQuote && tray && (
        <CommentSelectionBubble
          commentId={`description-${issue.id}`}
          quote={selectedQuote}
          authorLabel={t("issueDescription")}
          defaultAgentId={issue.assignee?.type === "agent" ? issue.assignee.id : undefined}
          onAdd={tray.addAnnotation}
          onDismiss={() => setSelectedQuote(null)}
        />
      )}
    </div>
  );
}
