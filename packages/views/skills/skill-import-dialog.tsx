import {
  ApiError, cliKindLabel, localSkillsQueryOptions, runtimesQueryOptions,
  useImportSkillGitHubMutation, useImportSkillRuntimeMutation, useImportSkillUploadMutation,
  type ImportSkillUploadInput, type SkillConflictPolicy, type SkillImportResult, type SkillSummary,
} from "@baton/core";
import { Button, Callout, Checkbox, Dialog, Field, Input, SegmentedControl, Select } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { LocalSkillSourceBadge, localSkillSourceLabel, orderedLocalSkillSources } from "./local-skill-source";

const modes = ["upload", "github", "runtime"] as const;
const modeLabels = { upload: "skillImportUpload", github: "skillImportGitHub", runtime: "skillImportRuntime" } as const;
const resolutions = { overwrite: "skillConflictOverwrite", rename: "skillConflictRename", skip: "skillConflictSkip" } as const;

export const CURATED_GITHUB_SKILLS = [
  {
    slug: "gemini-frontend-design",
    repo: "google-gemini/demolab",
    url: "https://github.com/google-gemini/demolab/tree/main/skills/gemini-frontend-design",
    descriptionKey: "skillPresetFrontendDesignDesc",
  },
  {
    slug: "a11y-debugging",
    repo: "ChromeDevTools/chrome-devtools-mcp",
    url: "https://github.com/ChromeDevTools/chrome-devtools-mcp/tree/main/skills/a11y-debugging",
    descriptionKey: "skillPresetA11yDebuggingDesc",
  },
  {
    slug: "extract-design-md",
    repo: "google-labs-code/stitch-skills",
    url: "https://github.com/google-labs-code/stitch-skills/tree/main/plugins/stitch-design/skills/extract-design-md",
    descriptionKey: "skillPresetExtractDesignMdDesc",
  },
  {
    slug: "enhance-prompt",
    repo: "google-labs-code/stitch-skills",
    url: "https://github.com/google-labs-code/stitch-skills/tree/main/plugins/stitch-utilities/skills/enhance-prompt",
    descriptionKey: "skillPresetEnhancePromptDesc",
  },
] as const;

type ImportJob = {
  name?: string;
  run: (onConflict: SkillConflictPolicy) => Promise<SkillImportResult>;
};

export function SkillImportDialog({ skills, onClose }: { skills: readonly SkillSummary[]; onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const tabsId = useId();
  const presetsId = useId();
  const conflictHeading = useRef<HTMLHeadingElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);
  const githubInput = useRef<HTMLInputElement>(null);
  const [mode, setMode] = useState<typeof modes[number]>("upload");
  const [local, setLocal] = useState<ImportSkillUploadInput>();
  const [url, setUrl] = useState("");
  const [runtimeId, setRuntimeId] = useState<string>();
  const [sourceFilter, setSourceFilter] = useState("all");
  const [selected, setSelected] = useState<string[]>([]);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<{ name?: string; conflict: boolean; message: string }>();
  const [remaining, setRemaining] = useState<ImportJob[]>([]);
  const [processed, setProcessed] = useState(0);
  const upload = useImportSkillUploadMutation(api, id);
  const github = useImportSkillGitHubMutation(api, id);
  const runtimeImport = useImportSkillRuntimeMutation(api, id);
  const runtimes = useQuery({ ...runtimesQueryOptions(api, id), enabled: mode === "runtime" });
  const online = runtimes.data?.runtimes.filter(runtime => runtime.online) ?? [];
  const activeRuntimeId = runtimeId !== undefined
    ? (online.some(runtime => runtime.id === runtimeId) ? runtimeId : "")
    : (online.length === 1 ? online[0]!.id : "");
  const candidates = useQuery({
    ...localSkillsQueryOptions(api, id, activeRuntimeId),
    enabled: mode === "runtime" && activeRuntimeId !== "",
  });
  const allCandidates = candidates.data?.skills ?? [];
  const presentSources = orderedLocalSkillSources(allCandidates.map(skill => skill.source));
  const activeSourceFilter = sourceFilter !== "all" && presentSources.includes(sourceFilter) ? sourceFilter : "all";
  const visibleCandidates = activeSourceFilter === "all"
    ? allCandidates
    : allCandidates.filter(skill => skill.source === activeSourceFilter);
  const allVisibleSelected = visibleCandidates.length > 0 && visibleCandidates.every(skill => selected.includes(skill.candidateId));
  const candidatesToImport = allCandidates.filter(skill => selected.includes(skill.candidateId));
  const canSubmit = mode === "upload" ? Boolean(local) : mode === "github" ? Boolean(url.trim()) :
    Boolean(activeRuntimeId && candidatesToImport.length && !candidates.isError);

  useEffect(() => {
    if (problem) conflictHeading.current?.focus();
  }, [problem]);

  async function run(jobs: ImportJob[], policy: SkillConflictPolicy = "abort", complete = 0) {
    if (pending) return;
    setPending(true);
    setProblem(undefined);
    try {
      for (const [index, job] of jobs.entries()) {
        try {
          await job.run(index === 0 ? policy : "abort");
        } catch (cause) {
          setRemaining(jobs.slice(index));
          setProcessed(complete + index);
          const conflict = cause instanceof ApiError && cause.status === 409 && cause.code === "skill_name_conflict";
          const existingId = conflict && cause.details && "existingId" in cause.details ? cause.details.existingId : undefined;
          const name = existingId ? skills.find(skill => skill.id === existingId)?.name : undefined;
          setProblem({ name: name ?? job.name, conflict, message: errorMessage(cause) });
          return;
        }
      }
      onClose();
    } finally {
      setPending(false);
    }
  }

  function start() {
    if (!canSubmit) return;
    if (mode === "upload" && local) {
      void run([{ run: onConflict => upload.mutateAsync({ ...local, onConflict }) }]);
    } else if (mode === "github") {
      void run([{ run: onConflict => github.mutateAsync({ url: url.trim(), onConflict }) }]);
    } else {
      void run(candidatesToImport.map(skill => ({
        name: skill.name,
        run: onConflict => runtimeImport.mutateAsync({
          runtimeId: activeRuntimeId, candidateId: skill.candidateId, onConflict,
        }),
      })));
    }
  }

  return (
    <Dialog title={t("skillImport")} size="lg" busy={pending} onClose={onClose}>
      <div className="grid gap-4">
        <Callout tone="warning"><strong>{t("skillTrustTitle")}</strong><p>{t("skillTrustNotice")}</p></Callout>
        {pending ? <p role="status" className="text-muted">{t("skillImportPending")}</p> : problem ? (
          <section className="grid gap-3">
            <h3 ref={conflictHeading} tabIndex={-1} className="font-semibold">
              {t(problem.conflict ? "skillConflictTitle" : "skillImportInterrupted")}
            </h3>
            <Callout tone="warning" role="alert">
              {problem.name && <p className="font-medium wrap-anywhere">{problem.name}</p>}
              <p>{problem.message}</p>
            </Callout>
            {processed > 0 && <p className="text-muted">{t("skillImportProcessed", { count: processed })}</p>}
            {problem.conflict && <p className="text-muted">{t("skillConflictHelp")}</p>}
            <div className="flex flex-wrap gap-2">
              <Button variant="ghost" onClick={onClose}>{t("skillConflictAbort")}</Button>
              {problem.conflict ? (Object.keys(resolutions) as (keyof typeof resolutions)[]).map(choice =>
                <Button key={choice} variant="ghost" onClick={() => { void run(remaining, choice, processed); }}>
                  {t(resolutions[choice])}
                </Button>
              ) : <>
                {processed === 0 && <Button variant="ghost" onClick={() => setProblem(undefined)}>{t("skillImportBack")}</Button>}
                <Button onClick={() => { void run(remaining, "abort", processed); }}>{t("retry")}</Button>
              </>}
            </div>
          </section>
        ) : (
          <form onSubmit={event => { event.preventDefault(); start(); }}>
            <fieldset className="grid min-w-0 gap-4">
              <div role="tablist" aria-label={t("skillImportSource")} className="flex gap-1 overflow-x-auto border-b border-divider">
                {modes.map((item, index) => (
                  <Button key={item} id={`${tabsId}-${item}`} variant="ghost" role="tab"
                    aria-selected={mode === item} aria-controls={`${tabsId}-panel`}
                    tabIndex={mode === item ? 0 : -1} className="shrink-0 whitespace-nowrap aria-selected:bg-info-surface max-sm:px-2"
                    onClick={() => setMode(item)} onKeyDown={event => {
                      const next = event.key === "ArrowRight" ? (index + 1) % modes.length :
                        event.key === "ArrowLeft" ? (index + modes.length - 1) % modes.length :
                          event.key === "Home" ? 0 : event.key === "End" ? modes.length - 1 : undefined;
                      const nextMode = next === undefined ? undefined : modes[next];
                      if (!nextMode) return;
                      event.preventDefault();
                      setMode(nextMode);
                      event.currentTarget.ownerDocument.getElementById(`${tabsId}-${nextMode}`)?.focus();
                    }}>{t(modeLabels[item])}</Button>
                ))}
              </div>
              <div role="tabpanel" id={`${tabsId}-panel`} aria-labelledby={`${tabsId}-${mode}`} className="grid gap-3">
                {mode === "upload" && <>
                  <Field label={t("skillUploadFiles")} hint={t("skillUploadHint")}>
                    {control => <Input {...control} ref={fileInput} type="file" multiple onChange={event => {
                      if (folderInput.current) folderInput.current.value = "";
                      const files = Array.from(event.target.files ?? []);
                      const [first] = files;
                      setLocal(first && files.length === 1 && /\.zip$/iu.test(first.name) ? { archive: first } :
                        files.length ? { files: files.map(file => ({ file, relPath: file.webkitRelativePath || file.name })) } : undefined);
                    }} />}
                  </Field>
                  <Field label={t("skillUploadFolder")}>
                    {control => <Input {...control} ref={folderInput} type="file" multiple {...{ webkitdirectory: "" }} onChange={event => {
                      if (fileInput.current) fileInput.current.value = "";
                      const files = Array.from(event.target.files ?? []);
                      setLocal(files.length ? { files: files.map(file => ({ file, relPath: file.webkitRelativePath || file.name })) }
                        : undefined);
                    }} />}
                  </Field>
                  {local && <p role="status" className="text-caption text-muted">{t("skillUploadSelected", {
                    count: local.archive ? 1 : local.files.length,
                  })}</p>}
                </>}
                {mode === "github" && <>
                  <Field label={t("skillGitHubUrl")} hint={t("skillGitHubHint")}>
                    {control => <Input {...control} ref={githubInput} type="url" required value={url}
                      placeholder="https://github.com/owner/repo/tree/ref/path"
                      onChange={event => setUrl(event.target.value)} />}
                  </Field>
                  <section aria-labelledby={presetsId} className="grid min-w-0 gap-2">
                    <p id={presetsId} className="text-caption font-medium text-muted">{t("skillGitHubPresets")}</p>
                    <div className="grid min-w-0 gap-2 sm:grid-cols-2">
                      {CURATED_GITHUB_SKILLS.map(preset => {
                        const active = url.trim() === preset.url;
                        return (
                          <button
                            key={preset.slug}
                            type="button"
                            aria-pressed={active}
                            onClick={() => {
                              setUrl(preset.url);
                              githubInput.current?.focus();
                            }}
                            className={`grid min-w-0 cursor-pointer gap-1 rounded-control border p-2.5 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                              active
                                ? "border-action bg-info-surface text-ink"
                                : "border-divider bg-surface text-ink hover:border-border-strong hover:bg-surface-subtle"
                            }`}
                          >
                            <span className="flex min-w-0 items-baseline justify-between gap-2">
                              <span className="truncate font-mono text-control font-medium">{preset.slug}</span>
                            </span>
                            <span className="truncate font-mono text-dense text-muted">{preset.repo}</span>
                            <span className="text-caption text-muted">{t(preset.descriptionKey)}</span>
                          </button>
                        );
                      })}
                    </div>
                  </section>
                </>}
                {mode === "runtime" && <>
                  <LoadFeedback queries={[runtimes]} />
                  {runtimes.data && !online.length && <p className="text-muted">{t("skillRuntimeOffline")}</p>}
                  {online.length > 0 && <Field label={t("skillRuntimeSelect")}>
                    {control => <Select {...control} value={activeRuntimeId} onChange={event => {
                      setRuntimeId(event.target.value);
                      setSourceFilter("all");
                      setSelected([]);
                    }}>
                      <option value="">{t("skillRuntimeChoose")}</option>
                      {online.map(runtime => <option key={runtime.id} value={runtime.id}>
                        {t("skillRuntimeOption", { name: runtime.machineName, cli: cliKindLabel(runtime.cliKind) })}
                      </option>)}
                    </Select>}
                  </Field>}
                  {activeRuntimeId && <>
                    <LoadFeedback queries={[candidates]} />
                    {candidates.data && !allCandidates.length && <p className="text-muted">{t("skillRuntimeEmpty")}</p>}
                    {visibleCandidates.length > 0 && (
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        {presentSources.length > 1 ? (
                          <SegmentedControl
                            label={t("skillLocalSourceFilter")}
                            size="sm"
                            value={activeSourceFilter}
                            onChange={setSourceFilter}
                            options={[
                              { value: "all", label: t("skillSourceAll"), count: allCandidates.length },
                              ...presentSources.map(source => ({
                                value: source,
                                label: localSkillSourceLabel(source),
                                count: allCandidates.filter(skill => skill.source === source).length,
                              })),
                            ]}
                          />
                        ) : <span />}
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() => {
                            const visibleIds = new Set(visibleCandidates.map(skill => skill.candidateId));
                            setSelected(current => allVisibleSelected
                              ? current.filter(candidateId => !visibleIds.has(candidateId))
                              : [...new Set([...current, ...visibleIds])]);
                          }}
                        >
                          {t(allVisibleSelected ? "skillSelectNone" : "skillSelectAll")}
                        </Button>
                      </div>
                    )}
                    {visibleCandidates.length > 0 && (
                      <div className="grid max-h-72 gap-2 overflow-y-auto pr-1">
                        {visibleCandidates.map(skill => (
                          <label key={skill.candidateId} className="flex cursor-pointer items-start gap-2 rounded-control border border-divider p-3">
                            <Checkbox checked={selected.includes(skill.candidateId)} onChange={event => setSelected(event.target.checked ?
                              [...selected, skill.candidateId] : selected.filter(candidateId => candidateId !== skill.candidateId))} />
                            <span className="grid min-w-0 gap-1 wrap-anywhere">
                              <span className="flex flex-wrap items-center gap-2">
                                <strong>{skill.name}</strong>
                                <LocalSkillSourceBadge source={skill.source} />
                              </span>
                              {skill.description && <span>{skill.description}</span>}
                              <span className="text-caption text-muted">{t("skillRuntimeSize", {
                                count: skill.fileCount, bytes: skill.totalBytes,
                              })}</span>
                            </span>
                          </label>
                        ))}
                      </div>
                    )}
                  </>}
                </>}
              </div>
              <div className="flex flex-wrap justify-end gap-2">
                <Button variant="ghost" onClick={onClose}>{t("cancel")}</Button>
                <Button type="submit" disabled={!canSubmit}>{t("skillImportSubmit")}</Button>
              </div>
            </fieldset>
          </form>
        )}
      </div>
    </Dialog>
  );
}
