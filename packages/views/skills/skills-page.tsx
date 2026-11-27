"use client";

import { paths, skillsQueryOptions, type SkillSummary } from "@baton/core";
import { Badge, Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { canManageAgents } from "../agents/agent-display";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeTimestamp } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { SkillForm } from "./skill-form";
import { SkillImportDialog } from "./skill-import-dialog";

const sources: Partial<Record<string, Parameters<typeof t>[0]>> = {
  manual: "skillSourceManual",
  upload: "skillSourceUpload",
  github: "skillSourceGitHub",
  runtime: "skillSourceRuntime",
  unknown: "skillSourceUnknown",
} as const;

export function SkillSource({ kind }: { kind: SkillSummary["sourceKind"] }) {
  return <Badge>{t(sources[kind] ?? "skillSourceUnknown")}</Badge>;
}

export function SkillsPage() {
  const workspace = useWorkspace();
  const skills = useQuery(skillsQueryOptions(useApi(), workspace.id));
  const [dialog, setDialog] = useState<"create" | "import">();
  const canManage = canManageAgents(workspace.role);
  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("skills")}</h1>
        {canManage && <div className="flex flex-wrap gap-2">
          <Button variant="ghost" onClick={() => setDialog("import")}>{t("skillImport")}</Button>
          <Button onClick={() => setDialog("create")}>{t("skillCreate")}</Button>
        </div>}
      </header>
      <LoadFeedback queries={[skills]} />
      {skills.data && (skills.data.skills.length ? (
        <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
          {skills.data.skills.map(skill => (
            <li key={skill.id} className="flex flex-wrap items-start justify-between gap-x-6 gap-y-2 p-4">
              <div className="min-w-0">
                <NavigationLink className="font-medium wrap-anywhere" href={paths.skill(workspace.slug, skill.id)}>
                  {skill.name}
                </NavigationLink>
                {skill.description && <p className="mt-1 max-w-prose whitespace-pre-wrap text-muted wrap-anywhere">
                  {skill.description}
                </p>}
              </div>
              <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
                <SkillSource kind={skill.sourceKind} />
                <RuntimeTimestamp value={skill.updatedAt} />
              </div>
            </li>
          ))}
        </ul>
      ) : <p className="text-muted">{t("skillsEmpty")}</p>)}
      {canManage && dialog === "create" && <SkillForm onClose={() => setDialog(undefined)} />}
      {canManage && dialog === "import" && <SkillImportDialog skills={skills.data?.skills ?? []} onClose={() => setDialog(undefined)} />}
    </section>
  );
}
