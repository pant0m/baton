"use client";

import {
  formatConsolidatedAnnotations,
  generateClientOpId,
  parseBusyRunConflict,
  useCreateCommentMutation,
  type Agent,
  type BusyRunConflict,
  type CreateCommentInput,
  type StagedCommentAnnotation,
} from "@baton/core";
import { Badge, Button, Callout, CloseIcon, Field, Input, Select, Textarea } from "@baton/ui";
import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { BusyRunDialog } from "./busy-run-dialog";

export interface StagedAnnotationEntry extends StagedCommentAnnotation {
  replyRootId?: string;
  defaultAgentId?: string;
}

interface AnnotationTrayContextValue {
  hasSharedTray: boolean;
  staged: readonly StagedAnnotationEntry[];
  mentionAgentId: string;
  setMentionAgentId: (agentId: string) => void;
  addAnnotation: (entry: Omit<StagedAnnotationEntry, "id">) => void;
  removeAnnotation: (id: string) => void;
  clearAnnotations: () => void;
}

const AnnotationTrayContext = createContext<AnnotationTrayContextValue | null>(null);

export function useOptionalAnnotationTray() {
  return useContext(AnnotationTrayContext);
}

export function useAnnotationTrayState() {
  const [staged, setStaged] = useState<StagedAnnotationEntry[]>([]);
  const [mentionAgentId, setMentionAgentId] = useState("");
  const seqRef = useRef(0);

  const addAnnotation = useCallback((entry: Omit<StagedAnnotationEntry, "id">) => {
    const id = `ann-${++seqRef.current}`;
    setStaged(prev => {
      if (prev.length === 0 && entry.defaultAgentId) {
        setMentionAgentId(entry.defaultAgentId);
      }
      return [...prev, { ...entry, id }];
    });
  }, []);

  const removeAnnotation = useCallback((id: string) => {
    setStaged(prev => prev.filter(item => item.id !== id));
  }, []);

  const clearAnnotations = useCallback(() => {
    setStaged([]);
    setMentionAgentId("");
  }, []);

  return useMemo<AnnotationTrayContextValue>(
    () => ({
      hasSharedTray: true,
      staged,
      mentionAgentId,
      setMentionAgentId,
      addAnnotation,
      removeAnnotation,
      clearAnnotations,
    }),
    [staged, mentionAgentId, addAnnotation, removeAnnotation, clearAnnotations],
  );
}

export function CommentAnnotationTrayProvider({
  value,
  children,
}: {
  value: AnnotationTrayContextValue;
  children: ReactNode;
}) {
  return <AnnotationTrayContext.Provider value={value}>{children}</AnnotationTrayContext.Provider>;
}

export function CommentSelectionBubble({
  commentId,
  quote,
  authorLabel,
  replyRootId,
  defaultAgentId,
  onAdd,
  onDismiss,
}: {
  commentId: string;
  quote: string;
  authorLabel: string;
  replyRootId?: string;
  defaultAgentId?: string;
  onAdd: (entry: Omit<StagedAnnotationEntry, "id">) => void;
  onDismiss: () => void;
}) {
  const [composing, setComposing] = useState(false);
  const [note, setNote] = useState("");

  if (!composing) {
    return (
      <div
        data-selection-bubble={commentId}
        className="flex items-center gap-1.5 rounded-full border border-action/40 bg-info-surface px-2.5 py-1 text-caption shadow-(--shadow-popover) w-fit"
      >
        <Button
          size="sm"
          variant="secondary"
          className="min-h-6 px-2 py-0.5 text-caption"
          onMouseDown={event => event.preventDefault()}
          onClick={() => setComposing(true)}
        >
          {t("commentAnnotateSelection")}
        </Button>
        <button
          type="button"
          aria-label={t("close")}
          onClick={onDismiss}
          className="inline-flex size-5 cursor-pointer items-center justify-center rounded-full text-muted hover:bg-surface hover:text-ink [&_svg]:size-3"
        >
          <CloseIcon />
        </button>
      </div>
    );
  }

  function handleStage(event: React.FormEvent) {
    event.preventDefault();
    const trimmedNote = note.trim();
    if (!trimmedNote) return;
    onAdd({
      commentId,
      authorLabel,
      quote,
      note: trimmedNote,
      replyRootId,
      defaultAgentId,
    });
    onDismiss();
  }

  return (
    <form
      data-annotation-composer={commentId}
      onSubmit={handleStage}
      className="grid gap-2.5 rounded-control border border-action/35 bg-surface-subtle/70 p-3 shadow-xs"
    >
      <div className="grid gap-1">
        <span className="text-caption font-medium text-muted">{t("commentAnnotationQuoteLabel")}</span>
        <blockquote className="border-s-2 border-action/50 ps-2.5 text-caption text-muted italic line-clamp-3 wrap-anywhere">
          {quote}
        </blockquote>
      </div>
      <Field label={t("commentAnnotationNoteLabel")}>
        {props => (
          <Textarea
            {...props}
            autoFocus
            rows={2}
            required
            placeholder={t("commentAnnotationNotePlaceholder")}
            value={note}
            onChange={event => setNote(event.currentTarget.value)}
          />
        )}
      </Field>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" size="sm" disabled={!note.trim()}>
          {t("commentAnnotationAddStage")}
        </Button>
        <Button variant="ghost" size="sm" onClick={onDismiss}>
          {t("cancel")}
        </Button>
      </div>
    </form>
  );
}

export function CommentAnnotationTray({
  issueId,
  agents,
  tray,
}: {
  issueId: string;
  agents?: readonly Agent[];
  tray: AnnotationTrayContextValue;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const send = useCreateCommentMutation(api, wsId);
  const [summaryNote, setSummaryNote] = useState("");
  const [busy, setBusy] = useState<{ conflict: BusyRunConflict; input: CreateCommentInput; revision: number }>();

  const { staged, mentionAgentId, setMentionAgentId, removeAnnotation, clearAnnotations } = tray;
  const guest = useIsGuest();
  if (staged.length === 0) return null;

  const activeAgents = (agents ?? []).filter(agent => agent.archivedAt === null);
  const selectedAgent = mentionAgentId
    ? activeAgents.find(agent => agent.id === mentionAgentId)
    : undefined;

  const uniqueRootIds = [...new Set(staged.map(item => item.replyRootId).filter((v): v is string => Boolean(v)))];
  const singleReplyRootId = uniqueRootIds.length === 1 ? uniqueRootIds[0] : undefined;

  const error = send.isError && !parseBusyRunConflict(send.error) ? errorMessage(send.error) : undefined;

  async function submitInput(input: CreateCommentInput) {
    try {
      await send.mutateAsync({ issueId, input });
      setBusy(undefined);
      setSummaryNote("");
      clearAnnotations();
    } catch (cause) {
      const conflict = parseBusyRunConflict(cause);
      if (conflict) {
        setBusy(prev => ({ conflict, input, revision: (prev?.revision ?? 0) + 1 }));
      }
    }
  }

  function handleSendConsolidated() {
    const body = formatConsolidatedAnnotations(staged, {
      mentionActor: selectedAgent
        ? { type: "agent", id: selectedAgent.id, name: selectedAgent.name }
        : null,
      summaryNote,
    });
    if (!body.trim()) return;
    const input: CreateCommentInput = {
      body,
      ...(singleReplyRootId ? { replyToId: singleReplyRootId } : {}),
      client_op_id: generateClientOpId(),
    };
    void submitInput(input);
  }

  return (
    <section
      role="region"
      aria-label={t("commentAnnotationTrayLabel")}
      data-annotation-tray=""
      className="grid gap-3 rounded-panel border border-action/35 bg-info-surface/35 p-3.5 shadow-(--shadow-card)"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Badge tone="info">{t("commentAnnotationStagedCount", { count: staged.length })}</Badge>
        <Button
          variant="ghost"
          size="sm"
          disabled={send.isPending}
          onClick={() => {
            setSummaryNote("");
            clearAnnotations();
          }}
        >
          {t("commentAnnotationClearAll")}
        </Button>
      </div>

      <ol className="grid gap-2">
        {staged.map((item, idx) => (
          <li
            key={item.id}
            className="flex items-start justify-between gap-2 rounded-control border border-divider bg-surface px-3 py-2 text-caption"
          >
            <div className="grid min-w-0 gap-1">
              <blockquote className="border-s-2 border-action/50 ps-2 text-muted italic line-clamp-2 wrap-anywhere">
                {item.quote}
              </blockquote>
              <p className="text-ink wrap-anywhere">{item.note}</p>
            </div>
            <button
              type="button"
              aria-label={t("commentAnnotationRemoveItem", { index: idx + 1 })}
              disabled={send.isPending}
              onClick={() => removeAnnotation(item.id)}
              className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted hover:bg-danger-surface hover:text-danger-ink [&_svg]:size-3"
            >
              <CloseIcon />
            </button>
          </li>
        ))}
      </ol>

      <div className="grid gap-2.5 sm:grid-cols-2">
        {!guest && <Field label={t("commentAnnotationMentionLabel")}>
          {props => (
            <Select
              {...props}
              value={mentionAgentId}
              disabled={send.isPending}
              onChange={event => setMentionAgentId(event.currentTarget.value)}
            >
              <option value="">{t("commentAnnotationMentionNone")}</option>
              {activeAgents.map(agent => (
                <option key={agent.id} value={agent.id}>
                  @{agent.name}
                </option>
              ))}
            </Select>
          )}
        </Field>}
        <Field label={t("commentAnnotationNoteLabel")}>
          {props => (
            <Input
              {...props}
              placeholder={t("commentAnnotationSummaryPlaceholder")}
              disabled={send.isPending}
              value={summaryNote}
              onChange={event => setSummaryNote(event.currentTarget.value)}
            />
          )}
        </Field>
      </div>

      {error && !busy && <Callout tone="warning" role="alert">{error}</Callout>}

      <div className="flex flex-wrap justify-end gap-2">
        <Button
          size="sm"
          loading={send.isPending}
          onClick={handleSendConsolidated}
        >
          {t("commentAnnotationSendConsolidated")}
        </Button>
      </div>

      {busy && (
        <BusyRunDialog
          key={busy.revision}
          conflict={busy.conflict}
          hasAttachments={false}
          pending={send.isPending}
          error={error}
          onClose={() => {
            setBusy(undefined);
            send.reset();
          }}
          onConfirm={busyActions => {
            void submitInput({ ...busy.input, busy_actions: busyActions });
          }}
        />
      )}
    </section>
  );
}
