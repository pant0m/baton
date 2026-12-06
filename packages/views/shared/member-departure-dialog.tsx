"use client";

import { departureImpactQueryOptions, useRemoveMemberMutation, type DepartureImpact, type Member } from "@baton/core";
import { ConfirmDialog } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorDescriber } from "./error-message";
import { LoadFeedback } from "./load-feedback";

const impactLabels = [
  ["autopilots", "departurePauseAutopilots"],
  ["workflows", "departureTransferWorkflows"],
  ["pendingReviews", "departureTransferReviews"],
  ["squads", "departureLeaveSquads"],
  ["privateAgents", "departureArchiveAgents"],
  ["runtimes", "departureDisconnectRuntimes"],
  ["workspaceAgents", "departureDetachAgents"],
  ["cancelledRuns", "departureCancelRuns"],
  ["privateViews", "departureDeleteViews"],
  ["privateQuickActions", "departureDeleteQuickActions"],
  ["appConnections", "departureDeleteAppConnections"],
  ["sharedViews", "departureKeepSharedViews"],
] as const satisfies readonly (readonly [keyof DepartureImpact, MessageKey])[];

const describeError = errorDescriber({ last_owner: "errorLastOwner" });

export function MemberDepartureDialog({ member, onClose }: { member: Pick<Member, "userId" | "name">; onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const leaving = member.userId === me.user.id;
  const impact = useQuery(departureImpactQueryOptions(api, workspace.id, member.userId));
  const removeMember = useRemoveMemberMutation(api, workspace.id);
  const effects = impact.data ? impactLabels.flatMap(([field, label]) => {
    const count = impact.data[field];
    return count > 0 ? [t(label, { count })] : [];
  }) : [];

  return <ConfirmDialog title={t(leaving ? "memberConfirmLeaveWorkspace" : "memberConfirmRemove")}
    cancelLabel={t("cancel")} pending={removeMember.isPending} confirmDisabled={impact.isPending}
    error={removeMember.isError ? describeError(removeMember.error) : undefined}
    onClose={onClose} onConfirm={() => { void removeMember.mutateAsync(member.userId).then(onClose).catch(() => undefined); }}>
    <p className="text-muted">{leaving ? t("memberLeaveWorkspaceWarning", { workspace: workspace.name })
      : t("memberRemoveWarning", { name: member.name })}</p>
    <LoadFeedback queries={[impact]} />
    {effects.length > 0 && <ul className="list-disc space-y-1 pl-5 text-control tabular-nums">
      {effects.map(effect => <li key={effect}>{effect}</li>)}
    </ul>}
  </ConfirmDialog>;
}
