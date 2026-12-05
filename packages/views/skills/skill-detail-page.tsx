"use client";

import {
  paths, skillQueryOptions, useDeleteSkillFileMutation, useDeleteSkillMutation,
  useRefreshSkillMutation, useUpdateSkillMutation, useUpsertSkillFileMutation, type SkillDetail, type SkillFile,
} from "@baton/core";
import { Badge, BadgeRibbonIcon, Button, Callout, Checkbox, ConfirmDialog, Dialog, EmptyState, Field, Input, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { canManageAgents } from "../shared/agent-display";
import { errorMessage } from "../shared/error-message";
import { t, useLanguage } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeTimestamp } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { SkillForm } from "./skill-form";
import { SkillRevisionHistoryDialog } from "./skill-revision-history";
import { SkillSource } from "./skills-page";
import { TeamShell } from "../shared/team-shell";

export function SkillDetailPage({ id }: { id: string }) {
  useLanguage();
  const workspace = useWorkspace();
  const skill = useQuery(skillQueryOptions(useApi(), workspace.id, id));
  return (
    <TeamShell activeSection="skills">
      <section className="grid gap-5">
        <NavigationLink variant="title" className="justify-self-start text-caption text-muted! hover:text-ink!" href={paths.skills(workspace.slug)}>{t("skillBack")}</NavigationLink>
        <LoadFeedback queries={[skill]} />
        {skill.data && <SkillDetailView key={skill.data.id} skill={skill.data} />}
      </section>
    </TeamShell>
  );
}

type DetailAction =
  | { kind: "edit" | "addFile" | "history" }
  | { kind: "delete" }
  | { kind: "refresh" }
  | { kind: "editFile" | "deleteFile"; file: SkillFile };

function SkillDetailView({ skill }: { skill: SkillDetail }) {
  const workspace = useWorkspace();
  const api = useApi();
  const navigation = useNavigation();
  const canManage = canManageAgents(workspace.role);
  const remove = useDeleteSkillMutation(api, workspace.id);
  const refresh = useRefreshSkillMutation(api, workspace.id);
  const update = useUpdateSkillMutation(api, workspace.id);
  const removeFile = useDeleteSkillFileMutation(api, workspace.id);
  const [action, setAction] = useState<DetailAction>();
  const close = () => setAction(undefined);
  const confirmation = action?.kind === "delete" ? remove : action?.kind === "refresh" ? refresh : removeFile;
  const isGitHub = skill.sourceKind === "github";
  return (
    <>
      <header className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex min-w-0 items-center gap-3">
            <div aria-hidden="true" className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-info-surface text-action">
              <BadgeRibbonIcon />
            </div>
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{skill.name}</h1>
              <SkillSource kind={skill.sourceKind} />
              {skill.autoBind && <Badge tone="info">{t("skillAutoBindBadge")}</Badge>}
            </div>
          </div>
          <div className="flex flex-wrap gap-2">
            {canManage && <Button variant="secondary" size="sm" onClick={() => setAction({ kind: "edit" })}>{t("skillEdit")}</Button>}
            <Button variant="secondary" size="sm" onClick={() => setAction({ kind: "history" })}>{t("skillHistoryTitle")}</Button>
            {canManage && isGitHub && <Button variant="secondary" size="sm" onClick={() => setAction({ kind: "refresh" })}>{t("skillRefresh")}</Button>}
            {canManage && <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" onClick={() => setAction({ kind: "delete" })}>{t("skillDelete")}</Button>}
          </div>
        </div>
        {skill.description && <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{skill.description}</p>}
        <dl className="flex flex-wrap gap-x-8 gap-y-3">
          {isGitHub && <>
            <div className="min-w-0"><dt className="text-caption text-muted">{t("skillGitHubUrl")}</dt>
              <dd className="wrap-anywhere">{skill.sourceUrl}</dd></div>
            <div className="min-w-0"><dt className="text-caption text-muted">{t("skillSourceRef")}</dt>
              <dd className="wrap-anywhere">{skill.sourceRef}</dd></div>
          </>}
          <div><dt className="text-caption text-muted">{t("agentUpdatedAt")}</dt>
            <dd><RuntimeTimestamp value={skill.updatedAt} /></dd></div>
        </dl>
        {canManage && (
          <div className="grid gap-2 border-t border-divider pt-3">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <label className="inline-flex cursor-pointer items-center gap-2 text-control font-medium text-ink">
                <Checkbox
                  role="switch"
                  checked={skill.autoBind}
                  disabled={update.isPending}
                  onChange={event => {
                    update.mutate({ id: skill.id, input: { autoBind: event.target.checked } });
                  }}
                />
                <span>{t("skillAutoBindToggle")}</span>
              </label>
              <span className="text-caption text-muted">{t("skillAutoBindHint")}</span>
            </div>
            {update.isError && <Callout tone="warning" role="alert">{errorMessage(update.error)}</Callout>}
          </div>
        )}
      </header>
      <section className="grid min-w-0 gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
        <h2 className="text-heading font-semibold">{t("skillContent")}</h2>
        <pre className="rounded-control border border-divider bg-canvas p-3.5 font-mono text-caption whitespace-pre-wrap wrap-anywhere">
          {skill.content}
        </pre>
      </section>
      <section className="grid gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-heading font-semibold">{t("skillFiles")}</h2>
          {canManage && <Button variant="secondary" size="sm" onClick={() => setAction({ kind: "addFile" })}>{t("skillFileAdd")}</Button>}
        </div>
        {skill.files.length ? <ul className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          {skill.files.map(file => (
            <li key={file.id} className="grid gap-2 p-4 transition-colors hover:bg-surface-subtle/50">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <details className="min-w-0">
                  <summary className="cursor-pointer wrap-anywhere"><code>{file.relPath}</code>
                    <span className="ml-2 text-caption text-muted">{t("skillBytes", { count: file.sizeBytes })}</span>
                  </summary>
                  <pre className="mt-2 rounded-control border border-divider bg-canvas p-3.5 font-mono text-caption whitespace-pre-wrap wrap-anywhere">
                    {file.content}
                  </pre>
                </details>
                {canManage && <div className="flex flex-wrap gap-1">
                  <Button variant="secondary" size="sm" aria-label={t("skillFileEditNamed", { name: file.relPath })}
                    onClick={() => setAction({ kind: "editFile", file })}>{t("skillFileEdit")}</Button>
                  <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" aria-label={t("skillFileDeleteNamed", { name: file.relPath })}
                    onClick={() => setAction({ kind: "deleteFile", file })}>{t("skillFileDelete")}</Button>
                </div>}
              </div>
            </li>
          ))}
        </ul> : <EmptyState title={t("skillFilesEmpty")} className="py-6" />}
      </section>
      {canManage && action?.kind === "edit" && <SkillForm skill={skill} onClose={close} />}
      {action?.kind === "history" && <SkillRevisionHistoryDialog skill={skill} canManage={canManage} onClose={close} />}
      {canManage && (action?.kind === "addFile" || action?.kind === "editFile") &&
        <SkillFileForm skill={skill} file={action.kind === "editFile" ? action.file : undefined} onClose={close} />}
      {canManage && (action?.kind === "delete" || action?.kind === "refresh" || action?.kind === "deleteFile") &&
        <ConfirmDialog title={t(action.kind === "delete" ? "skillConfirmDelete" :
          action.kind === "refresh" ? "skillConfirmRefresh" : "skillConfirmFileDelete")}
          cancelLabel={t("cancel")} pending={confirmation.isPending}
          error={confirmation.isError ? errorMessage(confirmation.error) : undefined}
          onClose={() => { confirmation.reset(); close(); }} onConfirm={() => {
            if (action.kind === "delete") {
              void remove.mutateAsync(skill.id).then(() => {
                close();
                navigation.push(paths.skills(workspace.slug));
              }).catch(() => undefined);
            } else if (action.kind === "refresh") refresh.mutate(skill.id, { onSuccess: close });
            else removeFile.mutate({ id: skill.id, path: action.file.relPath }, { onSuccess: close });
          }}>
          <p className="text-muted">{action.kind === "delete" ? t("skillDeleteWarning") :
            action.kind === "refresh" ? t("skillRefreshWarning") :
              t("skillFileDeleteWarning", { name: action.file.relPath })}</p>
        </ConfirmDialog>}
    </>
  );
}

function SkillFileForm({ skill, file, onClose }: { skill: SkillDetail; file?: SkillFile; onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const upsert = useUpsertSkillFileMutation(api, id);
  const [duplicate, setDuplicate] = useState(false);
  return (
    <Dialog title={t(file ? "skillFileEdit" : "skillFileAdd")} busy={upsert.isPending} onClose={onClose}>
      <form onSubmit={event => {
        event.preventDefault();
        const form = new FormData(event.currentTarget);
        const relPath = file?.relPath ?? String(form.get("path")).trim();
        if (!file && skill.files.some(item => item.relPath.toLowerCase() === relPath.toLowerCase())) {
          setDuplicate(true);
          return;
        }
        setDuplicate(false);
        upsert.mutate({ id: skill.id, input: { relPath, content: String(form.get("content")), ...(!file && { createOnly: true }) } }, { onSuccess: onClose });
      }}>
        <fieldset disabled={upsert.isPending} className="grid min-w-0 gap-4">
          <Field label={t("skillFilePath")} error={duplicate ? t("skillFileDuplicate") : undefined}>
            {control => <Input {...control} name="path" required readOnly={Boolean(file)} defaultValue={file?.relPath}
              autoFocus={!file} onChange={() => setDuplicate(false)} />}
          </Field>
          <Field label={t("skillFileContent")}>
            {control => <Textarea {...control} name="content" rows={8} defaultValue={file?.content}
              autoFocus={Boolean(file)} className="font-mono" />}
          </Field>
          {upsert.isError && <Callout tone="warning" role="alert">{errorMessage(upsert.error)}</Callout>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" loading={upsert.isPending}>{t("save")}</Button>
            <Button variant="ghost" onClick={onClose}>{t("cancel")}</Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  );
}
