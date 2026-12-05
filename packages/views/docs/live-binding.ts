import { authorColor, encode } from "@baton/editor";
import type { DocDetail, ApiClient } from "@baton/core";
import type { Editor } from "@tiptap/core";
import { Plugin } from "@tiptap/pm/state";
import { history } from "@tiptap/pm/history";
import { keymap } from "@tiptap/pm/keymap";
import {
  defaultCursorBuilder,
  redo,
  undo,
  yCursorPlugin,
  ySyncPlugin,
  yUndoPlugin,
} from "@tiptap/y-tiptap";
import {
  isVisitor,
  openLiveSession,
  releaseLiveSession,
  TERMINAL_REASONS,
  yieldWarmSessions,
  type LiveVisitor,
} from "../shared/live-sessions";
import type { DocumentSession } from "./document-session";

export type Visitor = LiveVisitor;
export type Presence = {
  mode: "solo" | "live" | "reconnecting";
  visitors: Visitor[];
};
type Grant = Extract<
  Awaited<ReturnType<ApiClient["docCollabTicket"]>>,
  { enabled: true }
>;

export function connectEditor(options: {
  editor: Editor;
  session: DocumentSession<DocDetail>;
  grant: Grant;
  url: string;
  renew: () => Promise<Awaited<ReturnType<ApiClient["docCollabTicket"]>>>;
  publish: (presence: Presence) => void;
  bound: (active: boolean) => void;
  /** `retrySoon` is set when a join can be retried right away. */
  ended: (reason: string, retrySoon?: boolean) => void;
}) {
  const { editor, session, grant, publish } = options;
  const live = openLiveSession({
    url: options.url,
    scope: {
      workspaceId: session.base.workspaceId,
      kind: "doc",
      id: session.base.id,
    },
    grant,
    renew: options.renew,
  });
  const { document, provider } = live;
  const soloPlugins = editor.state.plugins;
  let active = false,
    stopped = false;
  let locallyEdited = false;
  let disconnectBase: DocDetail | undefined;
  let mode: Presence["mode"] = "solo";
  let visitors: Visitor[] = [];
  let deadline: ReturnType<typeof setTimeout> | undefined;
  let transition: ReturnType<typeof setTimeout> | undefined;
  const update = () => publish({ mode, visitors });
  function stop(reason: string, notify = true) {
    if (stopped) return;
    clearTimeout(deadline);
    clearTimeout(transition);
    if (notify && session.isComposing) {
      transition = setTimeout(() => stop(reason), 50);
      return;
    }
    stopped = true;
    session.livePending = false;
    const content =
      active && !editor.isDestroyed
        ? encode(editor.state.doc)
        : session.draft.content;
    const baseContent = (disconnectBase ?? session.base).content;
    const hasUnsavedLocal =
      (active ? locallyEdited : content !== baseContent) &&
      (content !== baseContent || (active && provider.unsyncedChanges > 0));
    if (
      (reason === "rejected" || reason === "stale_epoch") &&
      hasUnsavedLocal
    ) {
      session.recordLiveClose(reason, grant.epoch, content);
    } else if (reason === "rejected") {
      session.rejectedLive = true;
    }
    if (active && !editor.isDestroyed) {
      options.bound(false);
      editor.view.updateState(
        editor.state.reconfigure({ plugins: soloPlugins }),
      );
      if (reason === "document_limit") {
        session.holdLimitedBody(disconnectBase ?? session.base, content);
      } else if (
        reason !== "rejected" &&
        locallyEdited &&
        (notify || disconnectBase || provider.unsyncedChanges > 0)
      )
        session.recoverBody(disconnectBase ?? session.base, content);
    }
    document.off("update", track);
    // Leaving a doc keeps its session connected for a quick return; any other
    // end means the session cannot continue.
    releaseLiveSession(live, reason === "unmount");
    if (notify) options.ended(reason, yieldWarmSessions(reason));
  }
  function bind() {
    if (stopped || !provider.synced) return;
    clearTimeout(transition);
    if (!session.canJoinLive && !active) {
      transition = setTimeout(bind, 100);
      return;
    }
    if (!active) {
      active = true;
      options.bound(true);
      const historyKeys = keymap({
        "Mod-z": (state) => {
          undo(state);
          return true;
        },
        "Mod-y": (state) => {
          redo(state);
          return true;
        },
        "Shift-Mod-z": (state) => {
          redo(state);
          return true;
        },
      });
      const nativeHistory = new Plugin({
        props: {
          handleDOMEvents: {
            beforeinput: (view, event) => {
              if (
                event.inputType !== "historyUndo" &&
                event.inputType !== "historyRedo"
              )
                return false;
              event.preventDefault();
              (event.inputType === "historyUndo" ? undo : redo)(view.state);
              return true;
            },
          },
        },
      });
      const soloHistory = history().spec.key;
      const plugins = [
        historyKeys,
        nativeHistory,
        ySyncPlugin(document.getXmlFragment("body")),
        yUndoPlugin(),
        yCursorPlugin(provider.awareness!, {
          awarenessStateFilter: (ours, theirs, state) =>
            ours !== theirs && isVisitor(state.user),
          cursorBuilder: (user) =>
            defaultCursorBuilder({
              ...user,
              color: authorColor(String(user.id)),
            }),
          selectionBuilder: (user) => ({
            style:
              "background-color: color-mix(in srgb, " +
              authorColor(String(user.id)) +
              " 30%, transparent)",
          }),
        }),
        ...soloPlugins.filter((plugin) => plugin.spec.key !== soloHistory),
      ];
      editor.view.updateState(editor.state.reconfigure({ plugins }));
      provider.setAwarenessField(
        "cursor",
        provider.awareness?.getLocalState()?.cursor ?? null,
      );
    }
    disconnectBase = undefined;
    mode = "live";
    update();
  }
  live.setHandlers({
    onRefused: (reason) => stop(reason),
    onUnsyncedChanges: (number) => {
      if (!stopped) session.livePending = active && number > 0;
    },
    onSynced: (state) => {
      if (!state || stopped) return;
      clearTimeout(deadline);
      deadline = undefined;
      bind();
    },
    onClose: (event) => {
      if (stopped) return;
      if (event.code === 1009) {
        stop("document_limit");
        return;
      }
      if (TERMINAL_REASONS.includes(event.reason)) {
        stop(event.reason);
      } else if (active) {
        disconnectBase ??= session.base;
        mode = "reconnecting";
        update();
        deadline ??= setTimeout(() => stop("disconnected"), 8000);
      }
    },
    onAuthenticationFailed: (reason) => stop(reason),
    onAwarenessChange: (states) => {
      visitors = states;
      if (active && !stopped) update();
    },
  });
  const track = (_update: Uint8Array, origin: unknown) => {
    if (active && origin !== provider) locallyEdited = true;
  };
  document.on("update", track);
  provider.composing = () => session.isComposing;
  if (provider.synced) queueMicrotask(bind);
  else deadline = setTimeout(() => stop("sync_timeout"), 8000);
  return {
    destroy: () => stop("unmount", false),
    drain: () => provider.drain(),
  };
}
