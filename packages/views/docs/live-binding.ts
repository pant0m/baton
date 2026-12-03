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
import { HocuspocusProvider } from "@hocuspocus/provider";
import { Doc } from "yjs";
import type { DocumentSession } from "./document-session";

export type Visitor = {
  type: "agent" | "member";
  id: string;
  name: string;
  avatar?: string;
};
export type Presence = {
  mode: "solo" | "live" | "reconnecting";
  visitors: Visitor[];
};
type Grant = Extract<
  Awaited<ReturnType<ApiClient["docCollabTicket"]>>,
  { enabled: true }
>;

function isVisitor(value: unknown): value is Visitor {
  return (
    typeof value === "object" &&
    value !== null &&
    "type" in value &&
    (value.type === "member" || value.type === "agent") &&
    "id" in value &&
    typeof value.id === "string" &&
    "name" in value &&
    typeof value.name === "string" &&
    (!("avatar" in value) || typeof value.avatar === "string")
  );
}

// Replaying incoming frames after ProseMirror consumes the final composition
// mutation also keeps Yjs relative positions meaningful across that edit.
class EditorProvider extends HocuspocusProvider {
  composing = () => false;
  queued: MessageEvent[] = [];
  override onMessage(event: MessageEvent) {
    if (this.composing()) this.queued.push(event);
    else {
      this.drain();
      super.onMessage(event);
    }
  }
  drain() {
    if (!this.composing())
      for (const event of this.queued.splice(0)) super.onMessage(event);
  }
}

export function connectEditor(options: {
  editor: Editor;
  session: DocumentSession<DocDetail>;
  grant: Grant;
  url: string;
  renew: () => Promise<Awaited<ReturnType<ApiClient["docCollabTicket"]>>>;
  publish: (presence: Presence) => void;
  bound: (active: boolean) => void;
  ended: (reason: string) => void;
}) {
  const { editor, session, grant, publish } = options;
  const document = new Doc();
  const soloPlugins = editor.state.plugins;
  let active = false,
    stopped = false,
    first = true;
  let locallyEdited = false;
  let disconnectBase: DocDetail | undefined;
  let mode: Presence["mode"] = "solo";
  let visitors: Visitor[] = [];
  let ownIdentity: Visitor | undefined;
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
    provider.destroy();
    document.destroy();
    if (notify) options.ended(reason);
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
  const provider = new EditorProvider({
    url: options.url,
    name: session.base.id + "/" + grant.epoch,
    document,
    token: async () => {
      const ticket = first ? grant : await options.renew();
      first = false;
      if (!ticket.enabled) {
        queueMicrotask(() => stop("archived"));
        throw new Error("archived");
      }
      if (ticket.epoch !== grant.epoch) {
        queueMicrotask(() => stop("stale_epoch"));
        throw new Error("stale_epoch");
      }
      // Awareness does not replace our own state with a same-clock echo.
      // Publish the local identity from the server-issued grant as well.
      const payload = ticket.ticket
        .split(".")[0]!
        .replace(/-/g, "+")
        .replace(/_/g, "/");
      const claims: unknown = JSON.parse(
        new TextDecoder().decode(
          Uint8Array.from(atob(payload), (c) => c.charCodeAt(0)),
        ),
      );
      if (isVisitor(claims)) {
        ownIdentity = {
          type: claims.type,
          id: claims.id,
          name: claims.name,
          avatar: claims.avatar,
        };
      }
      return ticket.ticket;
    },
    onAuthenticated: () => {
      if (ownIdentity && !stopped)
        provider.setAwarenessField("user", ownIdentity);
    },
    onUnsyncedChanges: ({ number }) => {
      if (!stopped) session.livePending = active && number > 0;
    },
    onSynced: ({ state }) => {
      if (!state || stopped) return;
      clearTimeout(deadline);
      deadline = undefined;
      bind();
    },
    onClose: ({ event }) => {
      if (stopped) return;
      if (event.code === 1009) {
        stop("document_limit");
        return;
      }
      if (
        [
          "archived",
          "rejected",
          "ticket_expired",
          "stale_epoch",
          "visitor_limit",
          "workspace_limit",
          "document_limit",
        ].includes(event.reason)
      ) {
        stop(event.reason);
      } else if (active) {
        disconnectBase ??= session.base;
        mode = "reconnecting";
        update();
        deadline ??= setTimeout(() => stop("disconnected"), 8000);
      }
    },
    onAuthenticationFailed: ({ reason }) => stop(reason),
    onAwarenessChange: ({ states }) => {
      visitors = [
        ...new Map(
          states
            .filter((s) => isVisitor(s.user))
            .map((s) => [s.user.id, s.user as Visitor]),
        ).values(),
      ];
      if (active && !stopped) update();
    },
  });
  document.on("update", (_update, origin) => {
    if (active && origin !== provider) locallyEdited = true;
  });
  provider.composing = () => session.isComposing;
  deadline = setTimeout(() => stop("sync_timeout"), 8000);
  return {
    destroy: () => stop("unmount", false),
    drain: () => provider.drain(),
  };
}
