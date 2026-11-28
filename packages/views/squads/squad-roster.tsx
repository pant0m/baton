import { paths, type Agent, type Member, type Runtime, type Squad, type SquadMember } from "@baton/core";
import { Avatar, Badge, Button, LeadBadgeIcon, SpeechIcon, StatusDot } from "@baton/ui";
import { agentName } from "../agents/actor-options";
import { useQuickChat } from "../chats/quick-chat-context";
import { format, t } from "../i18n";
import { tChats } from "../i18n/zh-chats";
import { tSquads } from "../i18n/zh-squads";
import { memberName } from "../issues/issue-display";
import { NavigationLink } from "../platform/navigation";
import { RuntimeCLIBadge } from "../runtimes/runtime-display";

function resolveMemberInfo(
  item: SquadMember,
  agents: readonly Agent[] | undefined,
  members: readonly Member[] | undefined,
  runtimes: readonly Runtime[] | undefined,
  membersTruncated: boolean | undefined,
) {
  if (item.memberType === "agent") {
    const agent = agents?.find(entry => entry.id === item.memberId);
    const runtime = agent?.runtimeId ? runtimes?.find(entry => entry.id === agent.runtimeId) : undefined;
    return {
      name: agentName(item.memberId, agents),
      kind: "agent" as const,
      typeLabel: tSquads("squadMemberTypeAgent"),
      agent,
      runtime,
      runtimeOnline: agent?.archivedAt ? false : runtime ? runtime.online : null,
      archived: Boolean(agent?.archivedAt),
    };
  }
  if (item.memberType === "member") {
    return {
      name: memberName(item.memberId, members, membersTruncated),
      kind: "member" as const,
      typeLabel: tSquads("squadMemberTypeMember"),
      agent: undefined,
      runtime: undefined,
      runtimeOnline: null,
      archived: false,
    };
  }
  return {
    name: item.memberId,
    kind: "member" as const,
    typeLabel: tSquads("squadMemberTypeUnknown"),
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
        <h2 className="text-heading font-semibold">{tSquads("squadRosterHeading")}</h2>
        <span className="text-caption text-muted tabular-nums">{squad.members.length}</span>
      </div>

      {leaderEntry && (
        <div className="grid gap-2">
          <p className="text-caption font-medium text-muted">{tSquads("squadLeadSection")}</p>
          <MemberCard item={leaderEntry} isLeader slug={slug} agents={agents} members={members}
            runtimes={runtimes} membersTruncated={membersTruncated} />
        </div>
      )}

      <div className="grid gap-2">
        <p className="text-caption font-medium text-muted">{tSquads("squadTeammatesSection")}</p>
        {teammates.length === 0 ? (
          <p className="rounded-control border border-dashed border-divider bg-canvas px-4 py-4 text-caption text-muted">
            {tSquads("squadNoTeammates")}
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
  const dotTone = info.archived ? "warning" : info.runtimeOnline === true ? "online" : info.runtimeOnline === false ? "offline" : undefined;

  return (
    <div className={`flex h-full items-start gap-3 rounded-control border p-3.5 ${
      isLeader
        ? "border-action/30 border-l-[3px] border-l-action bg-info-surface/40"
        : "border-divider bg-canvas/50"
    }`}>
      <Avatar name={info.name} kind={info.kind} size={isLeader ? "md" : "sm"}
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
              {tSquads("squadLeaderBadge")}
            </Badge>
          )}
          <Badge tone={item.memberType === "agent" ? "info" : "neutral"}>{info.typeLabel}</Badge>
          {info.runtime && <RuntimeCLIBadge cliKind={info.runtime.cliKind} />}
          {info.archived && <Badge tone="warning">{t("agentArchived")}</Badge>}
        </div>
        <p className="text-caption text-muted wrap-anywhere">
          {item.role || tSquads("squadRoleUnset")}
        </p>
      </div>
      {quickChat && chatAgent && (
        <Button variant="ghost" size="sm" className="-mt-0.5 -mr-1 border border-divider bg-surface"
          aria-label={format(tChats("quickChatWithNamedAgent"), { name: info.name })}
          title={format(tChats("quickChatWithNamedAgent"), { name: info.name })}
          onClick={() => quickChat.openDrawer({ agentId: chatAgent.id })}>
          <SpeechIcon />
          {tChats("quickChatRosterShort")}
        </Button>
      )}
    </div>
  );
}
