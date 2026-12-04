import {
  issuePullRequestsQueryOptions, useLinkIssuePullRequestMutation, useUnlinkIssuePullRequestMutation,
  type IssuePullRequest, type PullRequestProvider, type PullRequestState,
} from "@baton/core";
import { Badge, Button, Callout, CloseIcon, Field, Input, PropertyRow, type BadgeTone } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { isHttpUrl } from "../runs/run-display";
import { errorMessage } from "../shared/error-message";

const prProviderLabels: Record<PullRequestProvider, MessageKey> = {
  github: "issuePrProviderGithub",
  gitlab: "issuePrProviderGitlab",
  gitea: "issuePrProviderGitea",
  unknown: "issuePrProviderUnknown",
};

const prStateMeta: Record<PullRequestState, { label: MessageKey; tone: BadgeTone }> = {
  open: { label: "issuePrStateOpen", tone: "info" },
  draft: { label: "issuePrStateDraft", tone: "neutral" },
  merged: { label: "issuePrStateMerged", tone: "success" },
  closed: { label: "issuePrStateClosed", tone: "danger" },
  unknown: { label: "issuePrStateUnknown", tone: "neutral" },
};

function ciStatusMeta(status: string): { label: string; tone: BadgeTone } | null {
  const normalized = status.trim().toLowerCase();
  if (!normalized || normalized === "unknown") return null;
  if (normalized === "passed" || normalized === "success") return { label: t("issuePrCiPassed"), tone: "success" };
  if (normalized === "failed" || normalized === "failure" || normalized === "error") {
    return { label: t("issuePrCiFailed"), tone: "danger" };
  }
  if (normalized === "pending" || normalized === "running" || normalized === "queued" || normalized === "in_progress") {
    return { label: t("issuePrCiPending"), tone: "warning" };
  }
  return { label: status, tone: "neutral" };
}

function PullRequestRow({ pr, unlinking, onUnlink }: {
  pr: IssuePullRequest;
  unlinking: boolean;
  onUnlink: () => void;
}) {
  const state = prStateMeta[pr.state] ?? prStateMeta.unknown;
  const ci = ciStatusMeta(pr.ciStatus);
  const hasStats = pr.additions > 0 || pr.deletions > 0;
  const labelText = pr.number > 0 ? `#${pr.number}` : t(prProviderLabels[pr.provider]);
  const fullLabel = pr.title ? `${labelText} ${pr.title}` : (pr.repoFullName || pr.url);

  return (
    <li className="group grid min-w-0 gap-1 px-1.5 py-1 text-caption">
      <div className="flex min-w-0 items-start justify-between gap-1.5">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <Badge tone="neutral">{t(prProviderLabels[pr.provider])}</Badge>
          <Badge tone={state.tone}>{t(state.label)}</Badge>
        </div>
        <button
          type="button"
          disabled={unlinking}
          aria-label={t("issuePrUnlinkNamed", { title: fullLabel })}
          title={t("issuePrUnlink")}
          onClick={onUnlink}
          className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted opacity-70 transition-colors hover:bg-danger-surface hover:text-danger-ink hover:opacity-100 focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:opacity-40 [&_svg]:size-3"
        >
          <CloseIcon />
        </button>
      </div>
      {isHttpUrl(pr.url) ? (
        <a
          href={pr.url}
          target="_blank"
          rel="noreferrer"
          className="min-w-0 font-medium text-ink transition-colors hover:text-action hover:underline wrap-anywhere"
        >
          {pr.number > 0 && <span className="me-1 font-mono text-muted">#{pr.number}</span>}
          <span>{pr.title || pr.repoFullName || pr.url}</span>
        </a>
      ) : (
        <span className="min-w-0 font-medium text-ink wrap-anywhere">{fullLabel}</span>
      )}
      {(hasStats || ci) && (
        <div className="flex flex-wrap items-center gap-1.5 tabular-nums">
          {hasStats && (
            <span className="inline-flex items-center gap-1 font-mono text-dense">
              <span className="text-success-ink">+{pr.additions}</span>
              <span className="text-danger-ink">-{pr.deletions}</span>
            </span>
          )}
          {ci && <Badge tone={ci.tone}>{ci.label}</Badge>}
        </div>
      )}
    </li>
  );
}

export function IssuePullRequestsSection({ issueId, adding, onClose, enabled }: {
  issueId: string; adding: boolean; onClose: () => void; enabled: boolean;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const prsQuery = useQuery({ ...issuePullRequestsQueryOptions(api, id, issueId), enabled });
  const linkPr = useLinkIssuePullRequestMutation(api, id);
  const unlinkPr = useUnlinkIssuePullRequestMutation(api, id);
  const [urlDraft, setUrlDraft] = useState("");
  const [urlError, setUrlError] = useState<string>();

  const pullRequests = prsQuery.data?.pullRequests ?? [];
  if (!enabled || (!adding && !pullRequests.length && !unlinkPr.isError)) return null;

  async function handleLink(event: React.FormEvent) {
    event.preventDefault();
    const trimmed = urlDraft.trim();
    if (!isHttpUrl(trimmed)) {
      setUrlError(t("issuePrUrlInvalid"));
      return;
    }
    setUrlError(undefined);
    try {
      await linkPr.mutateAsync({ issueId, input: { url: trimmed } });
      setUrlDraft("");
      onClose();
    } catch (cause) {
      setUrlError(errorMessage(cause));
    }
  }

  return (
    <section aria-label={t("issuePrHeading")} className="grid gap-2">
      {pullRequests.length > 0 && <PropertyRow label={t("issuePrHeading")}>
        <ul className="grid gap-2">
          {pullRequests.map(pr => (
            <PullRequestRow
              key={pr.id}
              pr={pr}
              unlinking={unlinkPr.isPending && unlinkPr.variables?.prId === pr.id}
              onUnlink={() => {
                unlinkPr.reset();
                unlinkPr.mutate({ issueId, prId: pr.id });
              }}
            />
          ))}
        </ul>
      </PropertyRow>}
      {unlinkPr.isError && (
        <Callout tone="warning" role="alert">{errorMessage(unlinkPr.error)}</Callout>
      )}

      {adding && (
        <form className="grid gap-2" noValidate onSubmit={event => { void handleLink(event); }}>
          <Field label={t("issuePrUrlLabel")} error={urlError}>
            {props => (
              <Input
                {...props}
                type="url"
                autoFocus
                spellCheck={false}
                placeholder={t("issuePrUrlPlaceholder")}
                disabled={linkPr.isPending}
                value={urlDraft}
                onChange={event => {
                  setUrlDraft(event.target.value);
                  setUrlError(undefined);
                }}
              />
            )}
          </Field>
          <div className="flex flex-wrap gap-1.5">
            <Button type="submit" size="sm" loading={linkPr.isPending}>{t("issuePrLinkSubmit")}</Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={linkPr.isPending}
              onClick={() => {
                onClose();
                setUrlDraft("");
                setUrlError(undefined);
                linkPr.reset();
              }}
            >
              {t("cancel")}
            </Button>
          </div>
        </form>
      )}
    </section>
  );
}
