"use client";

import {
  paths,
  useCancelPeerAskMutation,
  useIssuePeerAsks,
  useReplyPeerAskMutation,
  type Agent,
  type PeerAsk,
  type PeerAskStatus,
} from "@baton/core";
import { Badge, Button, Callout, Field, Textarea, type BadgeTone } from "@baton/ui";
import { useId, useState } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { agentName } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { IssueTime } from "./issue-display";

export const PEER_ASK_STATUS_META: Record<PeerAskStatus, { label: MessageKey; tone: BadgeTone }> = {
  pending: { label: "peerAskStatusPending", tone: "warning" },
  answered: { label: "peerAskStatusAnswered", tone: "success" },
  failed: { label: "peerAskStatusFailed", tone: "danger" },
  expired: { label: "peerAskStatusExpired", tone: "neutral" },
  cancelled: { label: "peerAskStatusCancelled", tone: "neutral" },
  unknown: { label: "peerAskStatusPending", tone: "neutral" },
};

function PeerAskCard({
  ask,
  issueId,
  slug,
  agents,
}: {
  ask: PeerAsk;
  issueId: string;
  slug: string;
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const replyMutation = useReplyPeerAskMutation(api, wsId);
  const cancelMutation = useCancelPeerAskMutation(api, wsId);

  const [replying, setReplying] = useState(false);
  const [replyDraft, setReplyDraft] = useState("");
  const [replyError, setReplyError] = useState<string>();

  const statusMeta = PEER_ASK_STATUS_META[ask.status] ?? PEER_ASK_STATUS_META.unknown;
  const askerLabel = agentName(ask.askerAgentId, agents);
  const targetLabel = agentName(ask.targetAgentId, agents);
  const mutationBusy = replyMutation.isPending || cancelMutation.isPending;

  async function handleReplySubmit(event: React.FormEvent) {
    event.preventDefault();
    const trimmed = replyDraft.trim();
    if (!trimmed) {
      setReplyError(t("peerAskReplyRequired"));
      return;
    }
    setReplyError(undefined);
    try {
      await replyMutation.mutateAsync({
        issueRef: issueId,
        issueId,
        askId: ask.id,
        body: trimmed,
      });
      setReplyDraft("");
      setReplying(false);
    } catch (cause) {
      setReplyError(errorMessage(cause));
    }
  }

  function handleCancelWaiting() {
    cancelMutation.reset();
    cancelMutation.mutate({
      issueRef: issueId,
      askId: ask.id,
    });
  }

  return (
    <li
      data-peer-ask-id={ask.id}
      className="grid gap-1.5 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 text-caption"
    >
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <span className="font-medium text-ink wrap-anywhere">
          @{askerLabel} → @{targetLabel}
        </span>
        <span className="text-muted">
          <IssueTime value={ask.resolvedAt ?? ask.createdAt} />
        </span>
      </div>

      <div className="flex flex-wrap items-center gap-1.5">
        <Badge tone={statusMeta.tone}>{t(statusMeta.label)}</Badge>
        {ask.resumeState === "enqueued" && (
          ask.resumeRunId ? (
            <NavigationLink href={paths.run(slug, ask.resumeRunId)}>
              <Badge tone="info">{t("peerAskResumeEnqueued")}</Badge>
            </NavigationLink>
          ) : (
            <Badge tone="info">{t("peerAskResumeEnqueued")}</Badge>
          )
        )}
        {ask.resumeState === "pending" && (
          <Badge tone="neutral">{t("peerAskResumePending")}</Badge>
        )}
      </div>

      {ask.questionBody.trim().length > 0 && (
        <p className="text-ink line-clamp-3 whitespace-pre-wrap wrap-anywhere">
          {ask.questionBody}
        </p>
      )}

      {ask.status === "answered" && ask.replyBody.trim().length > 0 && (
        <div className="rounded-control border border-divider/70 bg-surface px-2 py-1.5 text-caption">
          <span className="font-medium text-muted">{t("peerAskReplyPreviewLabel")}</span>
          <span className="text-ink line-clamp-3 whitespace-pre-wrap wrap-anywhere">{ask.replyBody}</span>
        </div>
      )}

      {ask.status === "pending" && (
        replying ? (
          <form onSubmit={event => void handleReplySubmit(event)} className="grid gap-2 pt-1">
            <Field label={t("peerAskReplyInputLabel")} error={replyError}>
              {props => (
                <Textarea
                  {...props}
                  rows={2}
                  placeholder={t("peerAskReplyPlaceholder")}
                  disabled={mutationBusy}
                  value={replyDraft}
                  onChange={event => {
                    setReplyDraft(event.currentTarget.value);
                    setReplyError(undefined);
                  }}
                />
              )}
            </Field>
            <div className="flex flex-wrap gap-1.5">
              <Button type="submit" size="sm" loading={replyMutation.isPending}>
                {t("peerAskReplySubmit")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                disabled={mutationBusy}
                onClick={() => {
                  setReplying(false);
                  setReplyError(undefined);
                }}
              >
                {t("cancel")}
              </Button>
            </div>
          </form>
        ) : (
          <div className="flex flex-wrap items-center gap-1 pt-0.5">
            <Button
              variant="secondary"
              size="sm"
              disabled={mutationBusy}
              className="min-h-6 px-2 text-dense"
              onClick={() => {
                setReplyError(undefined);
                setReplying(true);
              }}
            >
              {t("peerAskReplyButton")}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              loading={cancelMutation.isPending}
              disabled={mutationBusy}
              className="min-h-6 px-2 text-dense text-danger-ink! hover:bg-danger-surface!"
              onClick={handleCancelWaiting}
            >
              {t("peerAskCancelButton")}
            </Button>
          </div>
        )
      )}

      {cancelMutation.isError && (
        <Callout tone="warning" role="alert">
          {errorMessage(cancelMutation.error)}
        </Callout>
      )}
    </li>
  );
}

export function IssuePeerAsksSection({
  issueId,
  agents,
}: {
  issueId: string;
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const heading = useId();
  const peerAsksQuery = useIssuePeerAsks(api, wsId, issueId);

  const asks = peerAsksQuery.data?.peer_asks ?? [];
  const pendingCount = asks.filter(item => item.status === "pending").length;

  return (
    <section
      aria-labelledby={heading}
      data-testid="issue-peer-asks-section"
      className="grid gap-2 border-t border-divider pt-3"
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          <h3 id={heading} className="text-control font-medium text-ink">
            {t("peerAsksTitle")}
          </h3>
          {asks.length > 0 && (
            <Badge tone={pendingCount > 0 ? "warning" : "neutral"}>{asks.length}</Badge>
          )}
        </div>
      </div>

      {asks.length > 0 ? (
        <ul className="grid gap-2">
          {asks.map(ask => (
            <PeerAskCard
              key={ask.id}
              ask={ask}
              issueId={issueId}
              slug={slug}
              agents={agents}
            />
          ))}
        </ul>
      ) : (
        peerAsksQuery.isSuccess && (
          <p className="text-caption text-muted">{t("peerAsksEmpty")}</p>
        )
      )}
    </section>
  );
}
