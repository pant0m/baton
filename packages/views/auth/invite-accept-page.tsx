"use client";

import {
  ApiError,
  meQueryOptions,
  paths,
  publicInviteQueryOptions,
  useAcceptInviteMutation,
  useLogoutMutation,
  type WorkspaceRole,
} from "@baton/core";
import { Badge, Button, Callout, type BadgeTone } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { formatDateTimeShort, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { errorDescriber } from "../shared/error-message";
import { FormPage } from "../shared/form-page";

const roleLabelKey = { owner: "roleOwner", admin: "roleAdmin", member: "roleMember", guest: "roleGuest" } as const;
const roleTones: Record<WorkspaceRole, BadgeTone> = { owner: "info", admin: "success", member: "neutral", guest: "accent" };

const inviteErrorMessage = errorDescriber({
  invite_unavailable: "inviteUnavailable",
  forbidden: "inviteEmailMismatchGeneric",
});

interface Phase5PublicInviteFields {
  maxUses?: number | null;
  useCount?: number;
  max_uses?: number | null;
  use_count?: number;
}

export function InviteAcceptPage({ token }: { token: string }) {
  useLanguage();
  const api = useApi();
  const { push, replace } = useNavigation();
  const inviteQuery = useQuery(publicInviteQueryOptions(api, token));
  const meQuery = useQuery({ ...meQueryOptions(api), retry: false });
  const accept = useAcceptInviteMutation(api);
  const logout = useLogoutMutation(api);

  const invite = inviteQuery.data;
  const me = meQuery.isSuccess ? meQuery.data : null;
  const loginParams = new URLSearchParams({ next: paths.inviteAccept(token) });
  if (invite?.email) loginParams.set("email", invite.email);
  const loginHref = `${paths.login()}?${loginParams.toString()}`;

  async function handleAccept() {
    try {
      const workspace = await accept.mutateAsync(token);
      replace(paths.issues(workspace.slug));
    } catch {
      // Surfaced via accept.error below.
    }
  }

  async function handleSwitchAccount() {
    try {
      await logout.mutateAsync();
      push(loginHref);
    } catch {
      // Surfaced via logout.error below.
    }
  }

  if (inviteQuery.isPending) {
    return (
      <FormPage title={t("invitePageTitle")}>
        <p role="status" className="text-muted">{t("loading")}</p>
      </FormPage>
    );
  }

  if (inviteQuery.isError || !invite) {
    const isNotFound = inviteQuery.error instanceof ApiError && inviteQuery.error.status === 404;
    return (
      <FormPage title={t("invitePageTitle")}>
        <Callout tone="warning" role="alert">
          {isNotFound ? t("inviteNotFound") : inviteErrorMessage(inviteQuery.error)}
        </Callout>
        <div className="flex flex-wrap gap-2">
          {!isNotFound && (
            <Button variant="secondary" onClick={() => void inviteQuery.refetch()}>{t("retry")}</Button>
          )}
          <NavigationLink href="/" variant="button">{t("backHome")}</NavigationLink>
        </div>
      </FormPage>
    );
  }

  if (invite.status !== "pending") {
    const titleKey = invite.status === "expired"
      ? "inviteExpiredTitle"
      : invite.status === "revoked"
        ? "inviteRevokedTitle"
        : "inviteAcceptedTitle";
    const descKey = invite.status === "expired"
      ? "inviteExpiredDesc"
      : invite.status === "revoked"
        ? "inviteRevokedDesc"
        : "inviteAcceptedDesc";
    return (
      <FormPage title={t(titleKey)}>
        <p className="-mt-2 text-muted">{t(descKey)}</p>
        <NavigationLink href="/" variant="button">{t("backHome")}</NavigationLink>
      </FormPage>
    );
  }

  const emailMismatch = Boolean(
    me && invite.email && invite.email.toLowerCase() !== me.user.email.toLowerCase(),
  );
  const extInvite = invite as typeof invite & Phase5PublicInviteFields;
  const rawMaxUses = extInvite.maxUses !== undefined ? extInvite.maxUses : extInvite.max_uses;
  const maxUses = rawMaxUses == null || rawMaxUses <= 0 ? null : rawMaxUses;
  const useCount = extInvite.useCount ?? extInvite.use_count;
  const showUsageBadge = (maxUses !== null && maxUses > 1) || (typeof useCount === "number" && useCount > 0);

  return (
    <FormPage title={t("inviteAcceptHeading", { workspace: invite.workspaceName })}>
      <p className="-mt-2 text-muted">
        {invite.inviterName
          ? t("inviteInvitedBy", { inviter: invite.inviterName })
          : t("inviteInvitedByFallback")}
      </p>

      <dl className="grid gap-2 rounded-control border border-divider bg-surface-subtle/50 p-3.5 text-caption">
        <div className="flex items-center justify-between gap-2">
          <dt className="text-muted">{t("inviteAssignedRole")}</dt>
          <dd><Badge tone={roleTones[invite.role]}>{t(roleLabelKey[invite.role])}</Badge></dd>
        </div>
        {showUsageBadge && (
          <div className="flex items-center justify-between gap-2">
            <dt className="text-muted">{t("inviteUsesColumn")}</dt>
            <dd>
              <Badge tone="neutral">
                {t("inviteUsesBadge", {
                  used: useCount ?? 0,
                  max: maxUses ?? "∞",
                })}
              </Badge>
            </dd>
          </div>
        )}
        {invite.email && (
          <p className="text-muted">{t("inviteRestrictedEmail", { email: invite.email })}</p>
        )}
        <p className="text-muted">
          {t("inviteExpiresLabel", { time: formatDateTimeShort(invite.expiresAt) })}
        </p>
      </dl>

      {accept.isError && (
        <Callout tone="warning" role="alert">{inviteErrorMessage(accept.error)}</Callout>
      )}
      {logout.isError && (
        <Callout tone="warning" role="alert">{inviteErrorMessage(logout.error)}</Callout>
      )}

      {meQuery.isPending ? (
        <Button disabled loading>{t("loading")}</Button>
      ) : me ? (
        emailMismatch ? (
          <div className="grid gap-3">
            <Callout tone="warning" role="alert">
              {t("inviteEmailMismatch", { current: me.user.email, expected: invite.email })}
            </Callout>
            <Button variant="secondary" loading={logout.isPending} onClick={() => void handleSwitchAccount()}>
              {t("inviteSwitchAccount")}
            </Button>
          </div>
        ) : (
          <Button loading={accept.isPending} onClick={() => void handleAccept()}>
            {t("inviteJoinWorkspace")}
          </Button>
        )
      ) : (
        <Button onClick={() => push(loginHref)}>
          {t("inviteLoginToJoin")}
        </Button>
      )}
    </FormPage>
  );
}
