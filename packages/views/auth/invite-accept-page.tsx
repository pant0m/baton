"use client";

import {
  ApiError,
  meQueryOptions,
  paths,
  publicInviteQueryOptions,
  useAcceptInviteMutation,
  useDeclineInviteMutation,
  useLogoutMutation,
} from "@baton/core";
import { Badge, Button, Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { formatDateTimeShort, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useDesktopBridge } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { errorDescriber } from "../shared/error-message";
import { FormPage } from "../shared/form-page";
import { providerSignOutUrl } from "../shared/provider-sign-out";
import { RoleBadge } from "../shared/workspace-role";

const inviteErrorMessage = errorDescriber({
  invite_unavailable: "inviteUnavailable",
  forbidden: "inviteEmailMismatchGeneric",
});

const terminalCopy = {
  expired: ["inviteExpiredTitle", "inviteExpiredDesc"],
  revoked: ["inviteRevokedTitle", "inviteRevokedDesc"],
  accepted: ["inviteAcceptedTitle", "inviteAcceptedDesc"],
  exhausted: ["inviteAcceptedTitle", "inviteAcceptedDesc"],
  declined: ["inviteDeclinedTitle"],
  unknown: ["inviteUnavailable"],
} as const;

export function InviteAcceptPage({ token }: { token: string }) {
  useLanguage();
  const api = useApi();
  const { push, replace, redirectExternal } = useNavigation();
  const bridge = useDesktopBridge();
  const inviteQuery = useQuery(publicInviteQueryOptions(api, token));
  const meQuery = useQuery({ ...meQueryOptions(api), retry: false });
  const accept = useAcceptInviteMutation(api);
  const decline = useDeclineInviteMutation(api);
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
      // The provider has to forget the account too, or signing in again returns to it.
      const endSessionUrl = providerSignOutUrl(await logout.mutateAsync(), bridge, paths.inviteAccept(token));
      if (endSessionUrl) redirectExternal(endSessionUrl);
      else push(loginHref);
    } catch {
      // Surfaced via logout.error below.
    }
  }

  if (inviteQuery.isPending || (invite?.status === "pending" && meQuery.isPending)) {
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

  const emailMismatch = Boolean(me && invite.email && invite.email.toLowerCase() !== me.user.email.toLowerCase());
  const fullMembership = me?.workspaces.find(item => item.id === invite.workspaceId && item.role !== "guest");
  const switchAccount = me && emailMismatch && (
    <div className="grid gap-3">
      <Callout tone="warning" role="alert">
        {t("inviteEmailMismatch", { current: me.user.email, expected: invite.email })}
      </Callout>
      <Button variant="secondary" loading={logout.isPending} onClick={() => void handleSwitchAccount()}>
        {t("inviteSwitchAccount")}
      </Button>
      {logout.isError && <Callout tone="warning" role="alert">{inviteErrorMessage(logout.error)}</Callout>}
    </div>
  );
  const declineButton = me && invite.status === "pending" && invite.email && !emailMismatch && (
    <Button variant="secondary" disabled={accept.isPending} loading={decline.isPending} onClick={() => decline.mutate(token)}>
      {t("inviteDecline")}
    </Button>
  );
  if (fullMembership && (invite.status === "pending" || (!invite.email && invite.status === "accepted"))) {
    return (
      <FormPage title={t("inviteAlreadyMember", { workspace: fullMembership.name })}>
        <div className="flex flex-wrap gap-2">
          <NavigationLink href={paths.issues(fullMembership.slug)} variant="button">{t("inviteOpenWorkspace")}</NavigationLink>
          {declineButton}
        </div>
        {switchAccount}
        {decline.isError && <Callout tone="warning" role="alert">{inviteErrorMessage(decline.error)}</Callout>}
      </FormPage>
    );
  }
  if (invite.status !== "pending") {
    const [titleKey, descKey] = terminalCopy[invite.status];
    return (
      <FormPage title={t(titleKey)}>
        {descKey && <p className="-mt-2 text-muted">{t(descKey)}</p>}
        {fullMembership ? (
          <NavigationLink href={paths.issues(fullMembership.slug)} variant="button">{t("inviteOpenWorkspace")}</NavigationLink>
        ) : <NavigationLink href="/" variant="button">{t("backHome")}</NavigationLink>}
      </FormPage>
    );
  }

  const { maxUses, useCount } = invite;
  const showUsageBadge = (maxUses !== null && maxUses > 1) || useCount > 0;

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
          <dd><RoleBadge role={invite.role} /></dd>
        </div>
        {showUsageBadge && (
          <div className="flex items-center justify-between gap-2">
            <dt className="text-muted">{t("inviteUsesColumn")}</dt>
            <dd>
              <Badge tone="neutral">
                {t("inviteUsesBadge", {
                  used: useCount,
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
      {decline.isError && <Callout tone="warning" role="alert">{inviteErrorMessage(decline.error)}</Callout>}
      {me ? (
        switchAccount || (
          <div className="flex flex-wrap gap-2">
            <Button loading={accept.isPending} disabled={decline.isPending} onClick={() => void handleAccept()}>
              {t("inviteJoinWorkspace")}
            </Button>
            {declineButton}
          </div>
        )
      ) : (
        <Button onClick={() => push(loginHref)}>
          {t("inviteLoginToJoin")}
        </Button>
      )}
    </FormPage>
  );
}
