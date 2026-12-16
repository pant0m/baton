import {
  issueQueryOptions, paths, pinsQueryOptions, useCreatePinMutation, useDeleteIssueMutation,
  useDeletePinMutation, useMarkIssueDuplicateMutation, useSnoozeIssueMutation, useUnsnoozeIssueMutation,
  type IssueDetail, type Status,
} from "@baton/core";
import { Badge, Button, ConfirmDialog, Menu, MoreHorizontalIcon, useCopy, type MenuItem } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { purgeLive } from "../shared/live-tickets";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { SnoozeDialog, snoozeMenuItems } from "../shared/snooze-dialog";
import { statusLabel } from "../shared/status-label";

export function IssueDuplicateBanner({ issue, statuses }: { issue: IssueDetail; statuses: readonly Status[] }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const canonicalRef = issue.duplicateOfId ?? "";
  const canonicalQuery = useQuery({
    ...issueQueryOptions(api, id, canonicalRef),
    enabled: Boolean(canonicalRef),
  });
  const markDuplicate = useMarkIssueDuplicateMutation(api, id);
  const guest = useIsGuest();
  const canonical = canonicalQuery.data?.identifier ?? issue.duplicateOfIdentifier ?? issue.duplicateOfId;
  const hasCanonical = Boolean(issue.duplicateOfId && canonical);
  const reverseDuplicates = issue.duplicates ?? [];
  if (!hasCanonical && reverseDuplicates.length === 0) return null;
  const canonicalStatus = canonicalQuery.data
    ? statuses.find(item => item.key === canonicalQuery.data.statusKey) ?? canonicalQuery.data.statusKey
    : undefined;

  return (
    <div className="grid gap-2">
      {hasCanonical && canonical && (
        <div
          data-testid="issue-duplicate-banner"
          className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-warning-ink/25 bg-warning-surface/70 px-3 py-2 text-caption"
        >
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <IssueHoverCard identifier={canonical} slug={slug} statuses={statuses}>
              <NavigationLink
                variant="title"
                href={paths.issue(slug, canonical)}
                className="inline-flex min-w-0 flex-wrap items-baseline gap-1.5 font-medium text-warning-ink!"
              >
                <span className="font-mono tabular-nums">{t("issueDuplicateBanner", { identifier: canonical })}</span>
                {canonicalQuery.data?.title && (
                  <span className="truncate font-normal text-ink/85">{canonicalQuery.data.title}</span>
                )}
              </NavigationLink>
            </IssueHoverCard>
            {canonicalStatus && <Badge tone="neutral">{statusLabel(canonicalStatus)}</Badge>}
          </div>
          {!guest && <Button
            variant="ghost"
            size="sm"
            className="min-h-7 px-2 text-caption"
            loading={markDuplicate.isPending}
            onClick={() => { void markDuplicate.mutateAsync({ id: issue.id, duplicateOf: null }).catch(() => undefined); }}
          >
            {t("issueDuplicateClear")}
          </Button>}
          {markDuplicate.isError && (
            <p role="alert" className="w-full text-caption text-error">{errorMessage(markDuplicate.error)}</p>
          )}
        </div>
      )}
      {reverseDuplicates.length > 0 && (
        <div
          data-testid="issue-reverse-duplicates-banner"
          className="grid gap-1.5 rounded-control border border-divider bg-surface-subtle/60 px-3 py-2 text-caption"
        >
          <span className="font-medium tabular-nums text-muted">
            {t("issueReverseDuplicatesHeading", { count: reverseDuplicates.length })}
          </span>
          <ul className="grid gap-1">
            {reverseDuplicates.map(dup => {
              const dupStatus = statuses.find(item => item.key === dup.statusKey) ?? dup.statusKey;
              return (
                <li key={dup.id} className="flex min-w-0 flex-wrap items-center gap-2">
                  <Badge tone="neutral">{statusLabel(dupStatus)}</Badge>
                  <IssueHoverCard identifier={dup.identifier} slug={slug} statuses={statuses}>
                    <NavigationLink
                      variant="title"
                      href={paths.issue(slug, dup.identifier)}
                      className="inline-flex min-w-0 items-baseline gap-1.5"
                    >
                      <span className="shrink-0 font-mono tabular-nums text-muted">{dup.identifier}</span>
                      <span className="truncate text-ink">{dup.title}</span>
                    </NavigationLink>
                  </IssueHoverCard>
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </div>
  );
}

export function IssueActionsMenu({
  issue,
  onRename,
  onCreateSubtask,
  onCopied,
  onPinError,
  onDeleting,
  onDeleted,
}: {
  issue: IssueDetail;
  onRename: () => void;
  onCreateSubtask: () => void;
  onCopied: (message: string) => void;
  onPinError: (error: unknown) => void;
  onDeleting?: (value: boolean) => void;
  onDeleted: () => void;
}) {
  const api = useApi();
  const { id, slug, role } = useWorkspace();
  const { me } = useAuth();
  const publicUrl = usePublicServerUrl();
  const pins = useQuery(pinsQueryOptions(api, id));
  const createPin = useCreatePinMutation(api, id);
  const deletePin = useDeletePinMutation(api, id);
  const snooze = useSnoozeIssueMutation(api, id);
  const unsnooze = useUnsnoozeIssueMutation(api, id);
  const remove = useDeleteIssueMutation(api, id);
  const { copy: writeClipboard } = useCopy();
  const [confirm, setConfirm] = useState(false);
  const [snoozeOpen, setSnoozeOpen] = useState(false);
  const pinned = pins.data?.pins.some(pin => pin.itemType === "issue" && pin.itemId === issue.id);
  const guest = useIsGuest();
  const canDelete = role === "owner" || role === "admin" ||
    (!guest && issue.creator.type === "member" && issue.creator.id === me.user.id);

  function copy(value: string, label: string) {
    void writeClipboard(value).then(ok => {
      if (ok) onCopied(label);
    });
  }

  function fullIssueUrl() {
    const href = paths.issue(slug, issue.identifier);
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    return `${base}${href}`;
  }

  const items: MenuItem[] = [
    { id: "rename", label: t("issueActionRename"), onSelect: () => onRename() },
    { id: "subtask", label: t("issueActionCreateSubtask"), onSelect: () => onCreateSubtask() },
    {
      id: "new-tab",
      label: t("issueActionOpenInNewTab"),
      onSelect: () => {
        if (typeof window !== "undefined") {
          window.open(publicUrl ? fullIssueUrl() : paths.issue(slug, issue.identifier), "_blank", "noopener,noreferrer");
        }
      },
    },
    {
      id: "pin",
      label: t(pinned ? "issueActionUnpinFromSidebar" : "issueActionPinToSidebar"),
      separatorBefore: true,
      disabled: !pins.data || createPin.isPending || deletePin.isPending,
      onSelect: () => {
        onPinError(undefined);
        createPin.reset();
        deletePin.reset();
        const mutation = pinned ? deletePin : createPin;
        void mutation.mutateAsync({ itemType: "issue", itemId: issue.id }).catch(cause => onPinError(cause));
      },
    },
    {
      id: "snooze",
      label: t("inboxSnooze"),
      submenu: snoozeMenuItems(
        {
          busy: snooze.isPending || unsnooze.isPending,
          onSnooze: (until) => {
            onPinError(undefined);
            snooze.reset();
            void snooze
              .mutateAsync({ issueRef: issue.identifier, snoozedUntil: until })
              .then(() =>
                onCopied(t("issueSnoozedNotice", { identifier: issue.identifier, time: formatDateTimeShort(until) })),
              )
              .catch((cause) => onPinError(cause));
          },
          onPickSnooze: () => {
            snooze.reset();
            setSnoozeOpen(true);
          },
          onUnsnooze: () => {
            onPinError(undefined);
            unsnooze.reset();
            void unsnooze
              .mutateAsync(issue.identifier)
              .then((result) => {
                if (result.changed > 0) {
                  onCopied(t("issueUnsnoozedNotice", { identifier: issue.identifier }));
                }
              })
              .catch((cause) => onPinError(cause));
          },
        },
        "snooze:",
      ),
    },
    {
      id: "copy-link",
      label: t("issueActionCopyLink"),
      onSelect: () => copy(fullIssueUrl(), t("issueCardLinkCopied", { identifier: issue.identifier })),
    },
    {
      id: "copy-title-link",
      label: t("issueActionCopyTitleLink"),
      onSelect: () => copy(`[${issue.identifier} ${issue.title}](${fullIssueUrl()})`, t("issueCardTitleLinkCopied", { identifier: issue.identifier })),
    },
    {
      id: "copy-id",
      label: t("issueActionCopyId"),
      onSelect: () => copy(issue.identifier, t("issueIdCopied", { identifier: issue.identifier })),
    },
    ...(canDelete ? [{
      id: "delete",
      label: t("issueDelete"),
      separatorBefore: true,
      danger: true,
      onSelect: () => {
        remove.reset();
        setConfirm(true);
      },
    }] : []),
  ];

  return (
    <>
      <Menu
        label={t("issueMoreActions")}
        align="end"
        items={items}
        triggerClassName="min-h-8 px-2"
        icon={<MoreHorizontalIcon />}
      />
      {snoozeOpen && (
        <SnoozeDialog
          busy={snooze.isPending}
          error={snooze.isError ? errorMessage(snooze.error) : undefined}
          onClose={() => setSnoozeOpen(false)}
          onSnooze={(until) => {
            void snooze
              .mutateAsync({ issueRef: issue.identifier, snoozedUntil: until })
              .then(() => {
                setSnoozeOpen(false);
                onCopied(t("issueSnoozedNotice", { identifier: issue.identifier, time: formatDateTimeShort(until) }));
              })
              .catch(() => undefined);
          }}
        />
      )}
      {canDelete && confirm && (
        <ConfirmDialog
          title={t("issueConfirmDelete")}
          cancelLabel={t("cancel")}
          danger
          pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error) : undefined}
          onClose={() => setConfirm(false)}
          onConfirm={() => {
            onDeleting?.(true);
            void remove.mutateAsync(issue.id).then(() => {
              purgeLive(scope => scope.kind === "issue" && scope.id === issue.id);
              onDeleted();
            }, () => onDeleting?.(false));
          }}
        >
          <p className="text-muted">{t("issueDeleteWarning")}</p>
        </ConfirmDialog>
      )}
    </>
  );
}
