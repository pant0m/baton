"use client";

import { paths, skillsQueryOptions, type SkillSummary } from "@baton/core";
import {
  BadgeRibbonIcon, Badge, Button, EmptyState, Input, SearchIcon, SegmentedControl, type BadgeTone,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { canManageAgents } from "../shared/agent-display";
import { t, useLanguage, type MessageKey } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { ChiefEmptyAction } from "../shared/chief-empty-action";
import { RuntimeTimestamp } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { SkillForm } from "./skill-form";
import { SkillImportDialog } from "./skill-import-dialog";
import { TeamShell } from "../shared/team-shell";

const sources = {
  manual: "skillSourceManual",
  upload: "skillSourceUpload",
  github: "skillSourceGitHub",
  runtime: "skillSourceRuntime",
  unknown: "skillSourceUnknown",
} as const satisfies Record<string, MessageKey>;

type SourceKind = keyof typeof sources;

const sourceTones = {
  manual: "neutral", upload: "neutral", github: "info", runtime: "success", unknown: "neutral",
} as const satisfies Record<SourceKind, BadgeTone>;

const sourceOrder = Object.keys(sources) as SourceKind[];

function sourceKindOf(kind: string): SourceKind {
  return sourceOrder.find(item => item === kind) ?? "unknown";
}

export function SkillSource({ kind }: { kind: SkillSummary["sourceKind"] }) {
  const source = sourceKindOf(kind);
  return <Badge tone={sourceTones[source]}>{t(sources[source])}</Badge>;
}

export function filterSkills(skills: readonly SkillSummary[], search: string, source: SourceKind | "all") {
  const needle = search.trim().toLocaleLowerCase();
  return skills.filter(skill => (source === "all" || sourceKindOf(skill.sourceKind) === source) &&
    (!needle || skill.name.toLocaleLowerCase().includes(needle) || skill.description.toLocaleLowerCase().includes(needle)));
}

export function SkillsPage() {
  useLanguage();
  const workspace = useWorkspace();
  const skills = useQuery(skillsQueryOptions(useApi(), workspace.id));
  const [dialog, setDialog] = useState<"create" | "import">();
  const [search, setSearch] = useState("");
  const [source, setSource] = useState<SourceKind | "all">("all");
  const canManage = canManageAgents(workspace.role);
  const all = skills.data?.skills;
  const presentSources = sourceOrder.filter(kind => all?.some(skill => sourceKindOf(skill.sourceKind) === kind));
  const activeSource = source !== "all" && presentSources.includes(source) ? source : "all";
  const visible = all && filterSkills(all, search, activeSource);
  const actions = canManage && <div className="flex flex-wrap gap-2">
    <Button variant="secondary" onClick={() => setDialog("import")}>{t("skillImport")}</Button>
    <Button onClick={() => setDialog("create")}>{t("skillCreate")}</Button>
  </div>;

  return (
    <TeamShell activeSection="skills">
      <section className="grid gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("skills")}</h1>
        {all?.length !== 0 && actions}
      </header>
      <LoadFeedback queries={[skills]} />
      {all?.length === 0 && (
        <EmptyState
          icon={<BadgeRibbonIcon />}
          title={t("skillsEmptyTitle")}
          description={t("skillsEmpty")}
          action={canManage ? (
            <div className="flex flex-wrap items-center justify-center gap-2">
              {actions}
              <ChiefEmptyAction prompt={t("emptyAskChiefSkillPrompt")} />
            </div>
          ) : undefined}
        />
      )}
      {!!all?.length && (
        <div className="flex flex-wrap items-center gap-3">
          <div className="relative min-w-48 flex-1 sm:max-w-xs">
            <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted">
              <SearchIcon />
            </span>
            <Input type="search" aria-label={t("skillSearchLabel")} placeholder={t("skillSearchPlaceholder")}
              value={search} onChange={event => setSearch(event.target.value)} className="h-8 pl-8 text-caption" />
          </div>
          {presentSources.length > 1 && (
            <SegmentedControl label={t("skillSourceFilter")} size="sm" value={activeSource} onChange={setSource}
              options={[
                { value: "all", label: t("skillSourceAll"), count: all.length },
                ...presentSources.map(kind => ({
                  value: kind, label: t(sources[kind]), count: all.filter(skill => sourceKindOf(skill.sourceKind) === kind).length,
                })),
              ]} />
          )}
        </div>
      )}
      {!!all?.length && visible?.length === 0 && <p className="text-muted">{t("skillSearchEmpty")}</p>}
      {!!visible?.length && (
        <ul aria-label={t("skills")} className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          {visible.map(skill => (
            <li key={skill.id} className="flex flex-wrap items-start justify-between gap-x-6 gap-y-1.5 px-4 py-3 transition-colors hover:bg-surface-subtle/50">
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <NavigationLink variant="title" className="text-body wrap-anywhere" href={paths.skill(workspace.slug, skill.id)}>
                    {skill.name}
                  </NavigationLink>
                  {skill.autoBind && <Badge tone="info">{t("skillAutoBindBadge")}</Badge>}
                </div>
                {skill.description && <p className="mt-0.5 max-w-prose text-control whitespace-pre-wrap text-muted wrap-anywhere">
                  {skill.description}
                </p>}
              </div>
              <div className="flex shrink-0 flex-wrap items-center gap-2 text-caption text-muted tabular-nums">
                <SkillSource kind={skill.sourceKind} />
                <RuntimeTimestamp value={skill.updatedAt} />
              </div>
            </li>
          ))}
        </ul>
      )}
      {canManage && dialog === "create" && <SkillForm onClose={() => setDialog(undefined)} />}
      {canManage && dialog === "import" && <SkillImportDialog skills={all ?? []} onClose={() => setDialog(undefined)} />}
      </section>
    </TeamShell>
  );
}
