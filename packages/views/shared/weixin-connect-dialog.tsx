"use client";

import {
  pollWeixinQR,
  refreshMessagingChannels,
  startWeixinQR,
  type MessagingChannel,
  type WeixinQRPollStatus,
  type WeixinQRSession,
} from "@baton/core";
import { Button, Callout, CheckIcon, CloseIcon, dialogMotionClassName, IconButton, useModalDialog } from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "./error-message";

export interface WeixinConnectDialogProps {
  agentId: string;
  agentName: string;
  open: boolean;
  onClose: () => void;
  onConnected?: (channel: MessagingChannel) => void;
}

const POLL_INTERVAL_MS = 2_000;
const MAX_CONSECUTIVE_POLL_ERRORS = 3;

export function WeixinConnectDialog({
  agentId,
  agentName,
  open,
  onClose,
  onConnected,
}: WeixinConnectDialogProps): ReactNode {
  if (!open) return null;
  return (
    <WeixinConnectDialogBody
      agentId={agentId}
      agentName={agentName}
      onClose={onClose}
      onConnected={onConnected}
    />
  );
}

function WeixinConnectDialogBody({
  agentId,
  agentName,
  onClose,
  onConnected,
}: Omit<WeixinConnectDialogProps, "open">) {
  const api = useApi();
  const workspace = useWorkspace();
  const queryClient = useQueryClient();
  const headingId = useId();
  const guideId = useId();
  const modal = useModalDialog({ onClose });

  const [attempt, setAttempt] = useState(0);
  const [phase, setPhase] = useState<"loading" | "ready" | "error">("loading");
  const [session, setSession] = useState<WeixinQRSession | null>(null);
  const [pollStatus, setPollStatus] = useState<WeixinQRPollStatus>("wait");
  const [error, setError] = useState<string>();
  const [guideOpen, setGuideOpen] = useState(false);

  const onConnectedRef = useRef(onConnected);
  useEffect(() => {
    onConnectedRef.current = onConnected;
  }, [onConnected]);

  // Start or regenerate a WeChat QR session whenever mounted or retry/regenerate is requested.
  useEffect(() => {
    let cancelled = false;
    setPhase("loading");
    setError(undefined);
    setSession(null);
    setPollStatus("wait");

    void startWeixinQR(api, agentId, { workspaceId: workspace.id }).then(
      nextSession => {
        if (cancelled) return;
        if (!nextSession.qrSvg) {
          setError(t("weixinQrLoadError"));
          setPhase("error");
          return;
        }
        setSession(nextSession);
        setPollStatus(
          nextSession.status === "scanned" || nextSession.status === "confirmed" || nextSession.status === "expired"
            ? nextSession.status
            : "wait",
        );
        setPhase("ready");
      },
      cause => {
        if (cancelled) return;
        setError(errorMessage(cause));
        setPhase("error");
      },
    );

    return () => {
      cancelled = true;
    };
  }, [api, agentId, workspace.id, attempt]);

  // Poll every 2 seconds while session is active and awaiting confirmation.
  const sessionId = session?.sessionId;
  const shouldPoll = phase === "ready" && Boolean(sessionId) && (pollStatus === "wait" || pollStatus === "scanned");

  useEffect(() => {
    if (!shouldPoll || !sessionId) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let controller: AbortController | undefined;
    let consecutiveErrors = 0;

    const schedule = () => {
      timer = setTimeout(() => {
        void tick();
      }, POLL_INTERVAL_MS);
    };

    const tick = async () => {
      if (cancelled) return;
      controller = new AbortController();
      try {
        const res = await pollWeixinQR(api, agentId, sessionId, {
          workspaceId: workspace.id,
          signal: controller.signal,
        });
        if (cancelled) return;
        consecutiveErrors = 0;
        setPollStatus(res.status);
        if (res.status === "confirmed") {
          void refreshMessagingChannels(queryClient, workspace.id);
          if (res.channel) onConnectedRef.current?.(res.channel);
          return;
        }
        if (res.status === "expired") {
          return;
        }
        schedule();
      } catch (cause) {
        if (cancelled) return;
        consecutiveErrors += 1;
        if (consecutiveErrors >= MAX_CONSECUTIVE_POLL_ERRORS) {
          setError(errorMessage(cause));
          setPhase("error");
          return;
        }
        schedule();
      }
    };

    schedule();

    return () => {
      cancelled = true;
      if (timer !== undefined) clearTimeout(timer);
      controller?.abort();
    };
  }, [api, agentId, queryClient, sessionId, shouldPoll, workspace.id]);

  function regenerate() {
    setAttempt(count => count + 1);
  }

  const qrSrc = session?.qrSvg
    ? `data:image/svg+xml;charset=utf-8,${encodeURIComponent(session.qrSvg)}`
    : undefined;

  return (
    <dialog
      {...modal}
      aria-labelledby={headingId}
      className={`m-auto max-h-[90vh] w-[calc(100%-2rem)] max-w-md flex-col overflow-hidden rounded-panel border border-divider bg-surface p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex ${dialogMotionClassName}`}
    >
      <header className="flex items-start justify-between gap-3 px-6 pt-5 pb-3">
        <div className="min-w-0">
          <h2 id={headingId} className="text-heading font-semibold tracking-tight text-ink">
            {t("weixinDialogTitle")}
          </h2>
          <p className="mt-1 text-caption text-muted wrap-anywhere">
            {t("weixinDialogSubtitle", { agentName })}
          </p>
        </div>
        <IconButton aria-label={t("weixinDialogClose")} title={t("weixinDialogClose")} onClick={onClose}>
          <CloseIcon />
        </IconButton>
      </header>

      <div className="flex min-h-0 flex-1 flex-col items-center gap-4 overflow-y-auto px-6 py-4 text-center">
        <div className={`relative flex h-60 w-60 shrink-0 items-center justify-center rounded-2xl border border-divider p-4 shadow-xs ${phase === "ready" ? "bg-white" : "bg-surface-subtle/50"}`}>
          {phase === "loading" && (
            <div
              aria-hidden="true"
              className="h-52 w-52 animate-pulse rounded-xl bg-surface-subtle motion-reduce:animate-none"
            />
          )}

          {phase === "error" && (
            <div className="grid justify-items-center gap-3 px-3 text-center">
              <p className="text-caption text-muted">{t("weixinQrLoadError")}</p>
              <Button variant="secondary" size="sm" onClick={regenerate}>
                {t("retry")}
              </Button>
            </div>
          )}

          {phase === "ready" && qrSrc && (
            <>
              <img
                src={qrSrc}
                alt={t("weixinQrAlt")}
                draggable={false}
                className={`h-52 w-52 select-none transition-opacity ${
                  pollStatus === "expired" ? "opacity-25 blur-[1px]" : ""
                }`}
              />
              {pollStatus === "expired" && (
                <div className="absolute inset-0 flex flex-col items-center justify-center gap-2.5 rounded-2xl bg-white/85 p-4 backdrop-blur-[2px]">
                  <Button size="sm" onClick={regenerate}>
                    {t("weixinQrRegenerate")}
                  </Button>
                </div>
              )}
              {pollStatus === "confirmed" && (
                <div className="absolute inset-0 flex items-center justify-center rounded-2xl bg-white/88 backdrop-blur-[1px]">
                  <span className="inline-flex size-14 items-center justify-center rounded-full bg-success-surface text-success-ink ring-1 ring-success-ink/20">
                    <CheckIcon />
                  </span>
                </div>
              )}
            </>
          )}
        </div>

        <div className="grid max-w-xs gap-1.5" role="status" aria-live="polite">
          {phase === "loading" && (
            <p className="text-caption text-muted">{t("weixinQrLoading")}</p>
          )}
          {phase === "error" && error && (
            <Callout tone="warning" role="alert">{error}</Callout>
          )}
          {phase === "ready" && pollStatus === "wait" && (
            <>
              <p className="text-control font-medium text-ink">{t("weixinStatusWait")}</p>
              <p className="text-caption text-muted">{t("weixinStatusWaitHint")}</p>
            </>
          )}
          {phase === "ready" && pollStatus === "scanned" && (
            <p className="inline-flex items-center justify-center gap-2 text-control font-medium text-warning-ink">
              <span aria-hidden="true" className="size-2 animate-pulse rounded-full bg-warning-ink motion-reduce:animate-none" />
              <span>{t("weixinStatusScanned")}</span>
            </p>
          )}
          {phase === "ready" && pollStatus === "confirmed" && (
            <p className="inline-flex items-center justify-center gap-1.5 text-control font-semibold text-success-ink">
              <CheckIcon />
              <span>{t("weixinStatusConfirmed")}</span>
            </p>
          )}
          {phase === "ready" && pollStatus === "expired" && (
            <p className="text-control font-medium text-muted">{t("weixinStatusExpired")}</p>
          )}
        </div>

        {guideOpen && (
          <section
            id={guideId}
            aria-label={t("weixinGuideTitle")}
            className="grid w-full gap-1.5 rounded-control border border-divider bg-surface-subtle/50 p-3.5 text-left text-caption text-muted"
          >
            <h3 className="font-medium text-ink">{t("weixinGuideTitle")}</h3>
            <p>{t("weixinGuideStep1")}</p>
            <p>{t("weixinGuideStep2")}</p>
            <p>{t("weixinGuideStep3")}</p>
          </section>
        )}
      </div>

      <footer className="flex shrink-0 items-center justify-between gap-2 border-t border-divider bg-surface-subtle/30 px-6 py-3.5">
        <Button
          variant="ghost"
          size="sm"
          aria-expanded={guideOpen}
          aria-controls={guideOpen ? guideId : undefined}
          onClick={() => setGuideOpen(current => !current)}
        >
          {t("weixinGuideToggle")}
        </Button>
        <Button variant="secondary" size="sm" onClick={onClose}>
          {t("close")}
        </Button>
      </footer>
    </dialog>
  );
}
