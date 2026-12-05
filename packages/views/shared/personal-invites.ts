"use client";

import {
  paths, personalInvitesQueryOptions, useAcceptPersonalInviteMutation, useDeclinePersonalInviteMutation, type PersonalInvite,
} from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { errorDescriber } from "./error-message";
import { roleLabel } from "./workspace-role";

const inviteError = errorDescriber({ invite_unavailable: "inviteUnavailable" });

export function personalInviteRole(invite: PersonalInvite) {
  const role = roleLabel(invite.role);
  return invite.role === "guest" ? `${role} · ${t("memberGuestProjectCount", { count: invite.projectCount })}` : role;
}

export function usePersonalInvites(userId: string) {
  const api = useApi();
  const { replace } = useNavigation();
  const query = useQuery(personalInvitesQueryOptions(api, userId));
  const accept = useAcceptPersonalInviteMutation(api);
  const decline = useDeclinePersonalInviteMutation(api);
  const error = accept.error ?? decline.error;
  return {
    query, invites: query.data ?? [], busy: accept.isPending || decline.isPending,
    error: error ? inviteError(error) : undefined,
    async accept(id: string) {
      decline.reset();
      try {
        const workspace = await accept.mutateAsync(id);
        replace(paths.issues(workspace.slug));
      } catch {
        // The mutation error stays visible after the switcher menu closes.
      }
    },
    decline(id: string) {
      accept.reset();
      decline.mutate(id);
    },
  };
}
