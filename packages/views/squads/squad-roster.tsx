import { paths, type Agent, type Member, type Runtime, type Squad, type SquadMember } from "@baton/core";
import { Avatar, Badge, Button, LeadBadgeIcon, SpeechIcon, StatusDot } from "@baton/ui";
import { AgentWorkloadBadge } from "../shared/agent-workload-badge";
import { agentName } from "../shared/actor-options";
import { useQuickChat } from "../chats/quick-chat-context";
import { t } from "../i18n";
import { memberName } from "../issues/issue-display";
import { NavigationLink } from "../platform/navigation";
import { RuntimeCLIBadge } from "../shared/runtime-display";
import { findById, findMember } from "../shared/actor-directory";

function resolveMemberInfo(
  item: SquadMember,
  agents: readonly Agent[] | undefined,
  members: readonly Member[] | undefined,
  runtimes: readonly Runtime[] | undefined,
  membersTruncated: boolean | undefined,
) {
  if (item.memberType === "agent") {
    const agent = findById(agents, item.memberId);
    const runtime = agent?.runtimeId ? findById(runtimes, agent.runtimeId) : undefined;
    return {
      name: agentName(item.memberId, agents),
      kind: "agent" as const,
      typeLabel: t("squadMemberTypeAgent"),
      avatar: agent?.avatar,
      isChiefOfStaff: agent?.isChiefOfStaff ?? false,
      agent,
      runtime,
      runtimeOnline: agent?.archivedAt ? false : runtime ? runtime.online : null,
      archived: Boolean(agent?.archivedAt),
    };
  }
  if (item.memberType === "member") {
    const member = findMember(members, item.memberId);
    return {
      name: memberName(item.memberId, members, membersTruncated),
      kind: "member" as const,
      typeLabel: t("squadMemberTypeMember"),
      avatar: member?.avatar,
      isChiefOfStaff: false,
      agent: undefined,
      runtime: undefined,
      runtimeOnline: null,
      archived: false,
    };
  }
  return {
    name: item.memberId,
    kind: "member" as const,
    typeLabel: t("squadMemberTypeUnknown"),
    avatar: undefined,
    isChiefOfStaff: false,
    agent: undefined,
    runtime: undefined,
    runtimeOnline: null,
    archived: false,
  };
}

export function SquadRoster({ squad, slug, agents, members, runtimes, membersTruncated }: {
  squad: Squad;
  slug: string;
  agents?: readonly Agent[];
  members?: readonly Member[];
  runtimes?: readonly Runtime[];
  membersTruncated?: boolean;
}) {
  const leaderMember = squad.members.find(
    item => item.isLeader || (item.memberType === "agent" && item.memberId === squad.leaderAgentId),
  );
  const teammates = squad.members.filter(item => item !== leaderMember);
  const leaderEntry: SquadMember | undefined = leaderMember ?? (squad.leaderAgentId ? {
    memberType: "agent",
    memberId: squad.leaderAgentId,
    role: "",
    position: 0,
    isLeader: true,
    createdAt: squad.createdAt,
  } : undefined);

  return (
    <section className="grid gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-heading font-semibold">{t("squadRosterHeading")}</h2>
        <span className="text-caption text-muted tabular-nums">{squad.members.length}</span>
      </div>

      {leaderEntry && (
        <div className="grid gap-2">
          <p className="text-caption font-medium text-muted">{t("squadLeadSection")}</p>
          <MemberCard item={leaderEntry} isLeader slug={slug} agents={agents} members={members}
            runtimes={runtimes} membersTruncated={membersTruncated} />
        </div>
      )}

      <div className="grid gap-2">
        <p className="text-caption font-medium text-muted">{t("squadTeammatesSection")}</p>
        {teammates.length === 0 ? (
          <p className="rounded-control border border-dashed border-divider bg-canvas px-4 py-4 text-caption text-muted">
            {t("squadNoTeammates")}
          </p>
        ) : (
          <ul className="grid gap-3 sm:grid-cols-2">
            {teammates.map(item => (
              <li key={`${item.memberType}:${item.memberId}`}>
                <MemberCard item={item} isLeader={false} slug={slug} agents={agents} members={members}
                  runtimes={runtimes} membersTruncated={membersTruncated} />
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}

function MemberCard({ item, isLeader, slug, agents, members, runtimes, membersTruncated }: {
  item: SquadMember;
  isLeader: boolean;
  slug: string;
  agents?: readonly Agent[];
  members?: readonly Member[];
  runtimes?: readonly Runtime[];
  membersTruncated?: boolean;
}) {
  const info = resolveMemberInfo(item, agents, members, runtimes, membersTruncated);
  const quickChat = useQuickChat();
  const chatAgent = quickChat && info.agent && !info.archived ? info.agent : undefined;
  const work = item.workload;
  const online = item.memberType === "agent" && work ? work.online || work.activeRunCount > 0 : info.runtimeOnline;
  const dotTone = info.archived ? "warning" : online === true ? "online" : online === false ? "offline" : undefined;

  return (
    <div className={`flex h-full items-start gap-3 rounded-control border p-3.5 ${
      isLeader
        ? "border-action/30 border-l-[3px] border-l-action bg-info-surface/40"
        : "border-divider bg-canvas/50"
    }`}>
      <Avatar name={info.name} kind={info.kind} size={isLeader ? "md" : "sm"}
        avatar={info.avatar} seed={item.memberId} isChiefOfStaff={info.isChiefOfStaff}
        badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
      <div className="grid min-w-0 flex-1 gap-1">
        <div className="flex flex-wrap items-center gap-1.5">
          {item.memberType === "agent" && info.agent ? (
            <NavigationLink variant="title" href={paths.agent(slug, info.agent.id)} className="wrap-anywhere">
              {info.name}
            </NavigationLink>
          ) : (
            <span className="font-medium text-ink wrap-anywhere">{info.name}</span>
          )}
          {isLeader && (
            <Badge tone="info">
              <LeadBadgeIcon />
              {t("squadLeaderBadge")}
            </Badge>
          )}
          <Badge tone={item.memberType === "agent" ? "info" : "neutral"}>{info.typeLabel}</Badge>
          {info.runtime && <RuntimeCLIBadge cliKind={info.runtime.cliKind} />}
          {work && (item.memberType === "agent"
            ? <AgentWorkloadBadge online={work.online} activeRunCount={work.activeRunCount} />
            : <Badge tone="neutral" className="tabular-nums">{t("workloadIssueCount", { count: work.issueCount })}</Badge>)}
          {info.archived && <Badge tone="warning">{t("agentArchived")}</Badge>}
        </div>
        <p className="text-caption text-muted wrap-anywhere">
          {item.role || t("squadRoleUnset")}
        </p>
        {work && work.issues.length > 0 && <ul className="grid gap-1">
          {work.issues.map(issue => <li key={issue.id} className="min-w-0 truncate text-caption">
            <NavigationLink variant="title" href={paths.issue(slug, issue.identifier)} title={issue.title}>
              <span className="mr-1 font-mono text-muted">{issue.identifier}</span> {issue.title}
            </NavigationLink>
          </li>)}
        </ul>}
      </div>
      {quickChat && chatAgent && (
        <Button variant="ghost" size="sm" className="-mt-0.5 -mr-1 border border-divider bg-surface"
          aria-label={t("quickChatWithNamedAgent", { name: info.name })}
          title={t("quickChatWithNamedAgent", { name: info.name })}
          onClick={() => quickChat.openDrawer({ agentId: chatAgent.id })}>
          <SpeechIcon />
          {t("quickChatRosterShort")}
        </Button>
      )}
    </div>
  );
}
