"use client";

import {
  skillRevisionQueryOptions, skillRevisionsQueryOptions, useRollbackSkillMutation,
  type SkillDetail, type SkillRevisionSummary,
} from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { LineDiffView } from "../shared/line-diff-view";
import { LoadFeedback } from "../shared/load-feedback";
import { RevisionHistoryDialog, type RevisionDetailProps } from "../shared/revision-history";

type SkillSnapshot = {
  name: string;
  description: string;
  content: string;
  files: readonly { relPath: string; content: string }[];
};

const emptySkill: SkillSnapshot = { name: "", description: "", content: "", files: [] };

function fileAnnotation(before?: string, after?: string) {
  if (before === undefined) return t("skillHistoryFileAdded");
  if (after === undefined) return t("skillHistoryFileDeleted");
  return undefined;
}

function SkillSnapshotDiff({ before, after }: { before: SkillSnapshot; after: SkillSnapshot }) {
  const oldFiles = new Map(before.files.map(file => [file.relPath, file.content]));
  const newFiles = new Map(after.files.map(file => [file.relPath, file.content]));
  const paths = [...new Set([...oldFiles.keys(), ...newFiles.keys()])].sort();
  const changed = paths.filter(path => oldFiles.get(path) !== newFiles.get(path));
  const unchanged = paths.length - changed.length;
  return (
    <div className="grid min-w-0 gap-5">
      <LineDiffView title={t("skillName")} before={before.name} after={after.name} />
      <LineDiffView title={t("agentDescription")} before={before.description} after={after.description} />
      <LineDiffView title={t("skillContent")} before={before.content} after={after.content} />
      {changed.map(path => (
        <LineDiffView key={path} title={path} path annotation={fileAnnotation(oldFiles.get(path), newFiles.get(path))}
          before={oldFiles.get(path) ?? ""} after={newFiles.get(path) ?? ""} />
      ))}
      {unchanged > 0 && <p className="text-caption text-muted">{t("skillHistoryFilesUnchanged", { count: unchanged })}</p>}
    </div>
  );
}

function SkillRevisionChanges({ skill, entry, previous, mode }: RevisionDetailProps<SkillRevisionSummary> & { skill: SkillDetail }) {
  const api = useApi();
  const workspace = useWorkspace();
  const target = useQuery(skillRevisionQueryOptions(api, workspace.id, skill.id, entry.revision));
  const baseRevision = mode === "previous" ? previous?.revision : undefined;
  const base = useQuery({
    ...skillRevisionQueryOptions(api, workspace.id, skill.id, baseRevision ?? entry.revision),
    enabled: baseRevision !== undefined,
  });
  const pending = baseRevision === undefined ? [target] : [target, base];
  if (!target.data || (baseRevision !== undefined && !base.data)) return <LoadFeedback queries={pending} />;
  const before = mode === "current" ? skill : baseRevision !== undefined && base.data ? base.data : emptySkill;
  return <SkillSnapshotDiff before={before} after={target.data} />;
}

export function SkillRevisionHistoryDialog({ skill, canManage, onClose }: {
  skill: SkillDetail;
  canManage: boolean;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const list = useQuery(skillRevisionsQueryOptions(api, workspace.id, skill.id));
  const rollback = useRollbackSkillMutation(api, workspace.id);
  return (
    <RevisionHistoryDialog
      label={t("skillHistoryTitle")}
      subject={skill.name}
      list={list}
      revisions={list.data?.revisions}
      currentSha256={list.data?.currentSha256}
      emptyText={t("revisionHistoryEmpty")}
      canRestore={canManage}
      restoreBody={entry => (
        <>
          <p>{t("skillHistoryRestoreBody", { revision: entry.revision })}</p>
          {entry.name !== skill.name && <p>{t("skillHistoryRestoreName", { name: entry.name })}</p>}
        </>
      )}
      onRestore={entry => rollback.mutateAsync({ id: skill.id, revision: entry.revision })}
      renderDetail={props => <SkillRevisionChanges skill={skill} {...props} />}
      onClose={onClose}
    />
  );
}
