"use client";

import type { Project, UpdateProjectInput } from "@baton/core";
import { Badge, Callout, IconPicker, Input, Textarea } from "@baton/ui";
import { lazy, Suspense, useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { useIsGuest } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import {
  ProjectDate, ProjectIcon, ProjectProgressBar, projectPriorityLabel, projectStatusLabel, projectStatusTones,
} from "./project-display";
import { ResourcesPanel } from "./resources-panel";

const ProjectProgressTrend = lazy(() =>
  import("./project-progress-trend").then(({ ProjectProgressTrend }) => ({ default: ProjectProgressTrend })),
);

const DESCRIPTION_DEBOUNCE_MS = 1200;

export function ProjectOverviewTab({
  project,
  deleting,
  showStatsSummary,
  canEdit,
  onUpdate,
}: {
  project: Project;
  deleting: boolean;
  showStatsSummary: boolean;
  canEdit: boolean;
  onUpdate: (input: UpdateProjectInput) => Promise<unknown>;
}) {
  const descHeadingId = useId();
  const guest = useIsGuest();
  const [iconOpen, setIconOpen] = useState(false);
  const [titleDraft, setTitleDraft] = useState(project.name);
  const [descriptionDraft, setDescriptionDraft] = useState(project.description);
  const [editingDescription, setEditingDescription] = useState(!project.description);
  const [saveState, setSaveState] = useState<"idle" | "saving" | "saved">("idle");
  const [saveError, setSaveError] = useState<string>();

  const latestRef = useRef({
    draft: descriptionDraft,
    saved: project.description,
    dirty: false,
    onUpdate,
  });
  latestRef.current.draft = descriptionDraft;
  latestRef.current.saved = project.description;
  latestRef.current.onUpdate = onUpdate;

  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    setTitleDraft(project.name);
  }, [project.name]);

  useEffect(() => {
    if (!latestRef.current.dirty) {
      setDescriptionDraft(project.description);
    }
  }, [project.description]);

  async function flushDescription(value: string) {
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    if (!latestRef.current.dirty || value === latestRef.current.saved) {
      latestRef.current.dirty = false;
      return;
    }
    latestRef.current.dirty = false;
    setSaveState("saving");
    setSaveError(undefined);
    try {
      await latestRef.current.onUpdate({ description: value });
      setSaveState("saved");
    } catch (cause) {
      latestRef.current.dirty = true;
      setSaveState("idle");
      setSaveError(errorMessage(cause));
    }
  }

  // Switching tabs or leaving the page within the debounce window keeps what the user typed.
  useEffect(() => () => {
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    if (latestRef.current.dirty && latestRef.current.draft !== latestRef.current.saved) {
      latestRef.current.dirty = false;
      void latestRef.current.onUpdate({ description: latestRef.current.draft }).catch(() => {});
    }
  }, []);

  async function commitTitle() {
    const trimmed = titleDraft.trim();
    if (!trimmed || [...trimmed].length > 80) {
      setTitleDraft(project.name);
      return;
    }
    if (trimmed === project.name) return;
    setSaveError(undefined);
    try {
      await onUpdate({ name: trimmed });
    } catch (cause) {
      setSaveError(errorMessage(cause));
      setTitleDraft(project.name);
    }
  }

  const { done, total, percent } = project.progress;

  return (
    <div data-project-overview-tab="" className="grid min-w-0 max-w-4xl gap-5">
      {saveError && <Callout tone="warning" role="alert">{saveError}</Callout>}

      <section className="grid gap-4 rounded-panel border border-divider bg-surface p-5 shadow-(--shadow-card)">
        {canEdit ? <div className="flex items-center gap-3">
          <IconPicker
            label={t("projectIconChange")}
            value={project.icon}
            customLabel={t("projectIconCustom")}
            clearLabel={t("projectIconNone")}
            open={iconOpen}
            onOpenChange={setIconOpen}
            onChange={icon => {
              setIconOpen(false);
              if (icon !== project.icon) {
                setSaveError(undefined);
                void onUpdate({ icon }).catch(cause => setSaveError(errorMessage(cause)));
              }
            }}
          />
          <div className="min-w-0 flex-1">
            <Input
              aria-label={t("projectTitleEditAria")}
              value={titleDraft}
              onChange={event => setTitleDraft(event.currentTarget.value)}
              onBlur={() => { void commitTitle(); }}
              onKeyDown={event => {
                if (event.key === "Enter") {
                  event.preventDefault();
                  event.currentTarget.blur();
                } else if (event.key === "Escape") {
                  setTitleDraft(project.name);
                  event.currentTarget.blur();
                }
              }}
              className="border-transparent! bg-transparent! px-2! text-heading! font-semibold! shadow-none! hover:border-divider! focus:border-action! focus:bg-surface!"
            />
          </div>
        </div> : (
          <p className="flex min-w-0 items-center gap-2 px-2 text-heading font-semibold wrap-anywhere">
            <ProjectIcon icon={project.icon} />
            <span className="min-w-0">{project.name}</span>
          </p>
        )}

        <div className="grid gap-2 border-t border-divider/70 pt-4">
          <div className="flex items-center justify-between gap-2">
            <h2 id={descHeadingId} className="text-heading font-semibold">{t("projectOverviewDescription")}</h2>
            {saveState === "saving" && <span role="status" className="text-caption text-muted">{t("saving")}</span>}
            {saveState === "saved" && <span role="status" className="text-caption text-muted">{t("saved")}</span>}
          </div>

          {!canEdit ? (
            <p className={`px-2 py-1.5 text-[14px] leading-relaxed whitespace-pre-wrap wrap-anywhere ${project.description ? "text-ink" : "text-muted"}`}>
              {project.description || t("projectOverviewNoDescription")}
            </p>
          ) : !editingDescription && project.description ? (
            <button
              type="button"
              onClick={() => setEditingDescription(true)}
              className="w-full cursor-text rounded-control px-2 py-1.5 text-left text-[14px] leading-relaxed whitespace-pre-wrap wrap-anywhere text-ink transition-colors hover:bg-surface-subtle/60"
            >
              {project.description}
            </button>
          ) : (
            <Textarea
              aria-labelledby={descHeadingId}
              rows={5}
              placeholder={project.description ? t("projectDescriptionPlaceholder") : t("projectOverviewNoDescription")}
              value={descriptionDraft}
              onChange={event => {
                const next = event.currentTarget.value;
                setDescriptionDraft(next);
                latestRef.current.draft = next;
                latestRef.current.dirty = next !== project.description;
                setSaveState("idle");
                if (timerRef.current) clearTimeout(timerRef.current);
                timerRef.current = setTimeout(() => {
                  void flushDescription(next);
                }, DESCRIPTION_DEBOUNCE_MS);
              }}
              onBlur={() => {
                void flushDescription(descriptionDraft).then(() => {
                  if (descriptionDraft.trim()) setEditingDescription(false);
                });
              }}
            />
          )}
        </div>
      </section>

      {showStatsSummary && (
        <section className="grid gap-3.5 rounded-panel border border-divider bg-surface p-5 shadow-(--shadow-card)">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-heading font-semibold">{t("projectOverviewStats")}</h2>
            <p className="font-medium tabular-nums">{t("projectPercent", { percent })}</p>
          </div>
          <ProjectProgressBar project={project} />
          <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            <div>
              <dt className="text-caption text-muted">{t("projectStatus")}</dt>
              <dd className="mt-1"><Badge tone={projectStatusTones[project.status]}>{projectStatusLabel(project.status)}</Badge></dd>
            </div>
            <div>
              <dt className="text-caption text-muted">{t("projectPriority")}</dt>
              <dd className="mt-1 font-medium">{projectPriorityLabel(project.priority)}</dd>
            </div>
            <div>
              <dt className="text-caption text-muted">{t("projectDoneCount")}</dt>
              <dd className="mt-1 font-medium tabular-nums">{done} / {total}</dd>
            </div>
            <div>
              <dt className="text-caption text-muted">{t("projectTargetDate")}</dt>
              <dd className="mt-1 tabular-nums"><ProjectDate value={project.targetDate} /></dd>
            </div>
          </dl>
          {!deleting && total > 0 && (
            <div className="border-t border-divider/70 pt-3">
              <Suspense fallback={<div className="h-24 animate-pulse rounded-control bg-surface-subtle/60 motion-reduce:animate-none" aria-hidden="true" />}>
                <ProjectProgressTrend projectId={project.id} targetDate={project.targetDate} enabled={!deleting} />
              </Suspense>
            </div>
          )}
        </section>
      )}

      {!guest && <ResourcesPanel projectId={project.id} deleting={deleting} />}
    </div>
  );
}
