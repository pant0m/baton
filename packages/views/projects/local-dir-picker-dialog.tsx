import {
  getCurrentWorkspaceId, refreshProjectResources, type BrowseDirsResponse, type Runtime,
} from "@baton/core";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Button, Callout, Checkbox, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select } from "@baton/ui";
import { useEffect, useId, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useAuth } from "../platform/auth-context";
import { useApi } from "../platform/api-context";
import { runtimeStatusLabel, useRuntimes } from "../shared/runtime-display";
import { LoadFeedback, RetryCallout } from "../shared/load-feedback";
import { deriveProjectResourceLabel } from "./project-form";

type Machine = Pick<Runtime, "id" | "machineId" | "machineName" | "generation" | "capabilities">;
type DirectoryMode = "in_place" | "worktree" | "docker_worktree";
const isWorktreeMode = (value: DirectoryMode) => value === "worktree" || value === "docker_worktree";
const modeLabels = {
  in_place: { title: "projectInPlace", hint: "projectInPlaceHint" },
  worktree: { title: "projectWorktree", hint: "projectWorktreeHint" },
  docker_worktree: { title: "projectDockerWorktree", hint: "projectDockerWorktreeHint" },
} as const;
type BrowseState = {
  seq: number;
  machine: Machine;
  path?: string;
  directory?: BrowseDirsResponse;
  status: "loading" | "ready" | "error" | "stale";
  error?: string;
};

function sameRuntime(a: Machine | undefined, b: Machine) {
  return a?.id === b.id && a.machineId === b.machineId && a.generation === b.generation;
}

export function LocalDirPickerDialog({ projectId, onClose }: { projectId: string; onClose: () => void }) {
  const api = useApi();
  const { me } = useAuth();
  const { id: workspaceId } = useWorkspace();
  const query = useRuntimes();
  const client = useQueryClient();
  const modeGroup = useId();
  const [browser, setBrowser] = useState<BrowseState>();
  const [userClearedMachine, setUserClearedMachine] = useState(false);
  const [showHidden, setShowHidden] = useState(false);
  const [manualPath, setManualPath] = useState("");
  const [label, setLabel] = useState("");
  const [mode, setMode] = useState<DirectoryMode>("in_place");
  const [modeTouched, setModeTouched] = useState(false);
  const [dockerImage, setDockerImage] = useState("");
  const [autoPr, setAutoPr] = useState(false);
  const [baseBranch, setBaseBranch] = useState("");
  const requestSeq = useRef(0);
  const selected = useRef<Machine | undefined>(undefined);
  useLayoutEffect(() => () => { requestSeq.current++; }, [workspaceId, projectId]);

  const machine = browser?.machine;
  const machines = new Map<string, Runtime>();
  for (const runtime of query.data?.runtimes ?? []) {
    if (runtime.online && (!machines.has(runtime.machineId) || machine?.id === runtime.id)) {
      machines.set(runtime.machineId, runtime);
    }
  }
  const onlineRuntime = machine && machines.get(machine.machineId);
  const online = machine && sameRuntime(onlineRuntime, machine);
  const directory = online ? browser?.directory : undefined;
  const allMachines = [...machines.values()];
  const ownMachines = allMachines.filter(item => item.ownerUserId === me.user.id);
  const singleMachine = allMachines.length === 1
    ? allMachines[0]
    : ownMachines.length === 1
      ? ownMachines[0]
      : undefined;
  const allEntries = directory?.entries ?? [];
  const hiddenCount = allEntries.filter(entry => entry.name.startsWith(".")).length;
  const visibleEntries = showHidden ? allEntries : allEntries.filter(entry => !entry.name.startsWith("."));
  const supportsWorktree = Boolean(onlineRuntime?.capabilities.localWorktree);
  const supportsDockerSandbox = Boolean(onlineRuntime?.capabilities.dockerSandbox);
  const effectiveMode: DirectoryMode = mode === "worktree" && !supportsWorktree ? "in_place" : mode;
  const canSave = browser?.status === "ready" && !!directory?.currentPath && directory.currentPath === manualPath;
  const absolutePath = /^(?:\/|[a-z]:[\\/]|\\\\)/iu.test(manualPath);

  useLayoutEffect(() => {
    if (!browser || online || browser.status === "stale") return;
    requestSeq.current++;
    selected.current = undefined;
    setBrowser({ seq: requestSeq.current, machine: browser.machine, status: "stale" });
  }, [browser, online]);

  useEffect(() => {
    if (browser || userClearedMachine || !singleMachine || getCurrentWorkspaceId() !== workspaceId) return;
    const seq = ++requestSeq.current;
    selected.current = singleMachine;
    const current = () => seq === requestSeq.current && sameRuntime(selected.current, singleMachine) &&
      getCurrentWorkspaceId() === workspaceId;
    setBrowser({ seq, machine: singleMachine, status: "loading" });
    void api.browseRuntimeDirs(singleMachine.id).then(
      result => {
        if (!current()) return;
        setManualPath(result.currentPath);
        setMode(result.isGitRepo && singleMachine.capabilities.localWorktree ? "worktree" : "in_place");
        setBrowser({ seq, machine: singleMachine, directory: result, status: "ready" });
      },
      cause => {
        if (!current()) return;
        setBrowser({ seq, machine: singleMachine, status: "error", error: errorMessage(cause) });
      },
    );
  }, [api, browser, singleMachine, userClearedMachine, workspaceId]);

  const add = useMutation({
    networkMode: "always",
    mutationFn: ({ seq, machineId, path, mode, label, dockerImage, autoPr, baseBranch }: {
      seq: number; machineId: string; path: string; mode: DirectoryMode; label?: string;
      dockerImage?: string; autoPr?: boolean; baseBranch?: string;
    }) =>
      seq === requestSeq.current && getCurrentWorkspaceId() === workspaceId
        ? api.addProjectResource(projectId, {
          kind: "local_directory",
          ref: {
            machineId,
            path,
            mode,
            ...(dockerImage && { dockerImage }),
            ...(autoPr && { autoPr: true }),
            ...(baseBranch && { baseBranch }),
          },
          label,
        })
        : Promise.resolve(undefined),
    onSuccess: async (resource, { seq }) => {
      if (!resource) return;
      await refreshProjectResources(client, workspaceId, projectId);
      if (seq === requestSeq.current && getCurrentWorkspaceId() === workspaceId) onClose();
    },
  });

  async function browse(target: Machine, path?: string) {
    if (getCurrentWorkspaceId() !== workspaceId) return;
    const seq = ++requestSeq.current;
    selected.current = target;
    const current = () => seq === requestSeq.current && sameRuntime(selected.current, target) &&
      getCurrentWorkspaceId() === workspaceId;
    add.reset();
    const retained = sameRuntime(browser?.machine, target) ? browser?.directory : undefined;
    setBrowser({ seq, machine: target, path, directory: retained, status: "loading" });
    try {
      const result = await api.browseRuntimeDirs(target.id, path);
      if (current()) {
        setManualPath(result.currentPath);
        if (!modeTouched) {
          setMode(result.isGitRepo && target.capabilities.localWorktree ? "worktree" : "in_place");
        } else if (!target.capabilities.localWorktree && mode === "worktree") {
          setMode("in_place");
        }
        setBrowser({ seq, machine: target, path, directory: result, status: "ready" });
      }
    } catch (cause) {
      if (current()) setBrowser({ seq, machine: target, path, directory: retained, status: "error", error: errorMessage(cause) });
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!canSave || browser.seq !== requestSeq.current || !directory || !machine || add.isPending || !sameRuntime(selected.current, machine) ||
      getCurrentWorkspaceId() !== workspaceId) return;
    const trimmedBaseBranch = baseBranch.trim();
    const trimmedDockerImage = dockerImage.trim();
    add.mutate({
      seq: browser.seq,
      machineId: machine.machineId,
      path: directory.currentPath,
      mode: effectiveMode,
      label: label.trim() || undefined,
      ...(effectiveMode === "docker_worktree" && trimmedDockerImage ? { dockerImage: trimmedDockerImage } : {}),
      ...(isWorktreeMode(effectiveMode) && autoPr ? { autoPr: true } : {}),
      ...(isWorktreeMode(effectiveMode) && trimmedBaseBranch ? { baseBranch: trimmedBaseBranch } : {}),
    });
  }

  return <Dialog title={t("projectAddLocalDirectory")} size="lg" busy={add.isPending} onClose={onClose}>
    <DialogForm onSubmit={submit}>
      <DialogBody>
        <div className="grid min-w-0 gap-4">
      <LoadFeedback queries={[query]} />
      {query.data && machines.size === 0 && <div className="grid gap-1 text-muted">
        <p>{t("projectNoOnlineMachines")}</p>
        <p>{t("runtimesStartHint", { command: "baton daemon start" })}</p>
      </div>}
      {(machines.size > 0 || machine) && <Field label={t("projectMachine")}>
        {control => <Select {...control} value={onlineRuntime?.id ?? machine?.id ?? ""} disabled={add.isPending} onChange={event => {
          const target = [...machines.values()].find(runtime => runtime.id === event.target.value);
          if (target) {
            setUserClearedMachine(false);
            if (sameRuntime(browser?.machine, target) && browser?.status !== "stale") return;
            void browse(target);
          } else {
            setUserClearedMachine(true);
            requestSeq.current++;
            selected.current = undefined;
            add.reset();
            setBrowser(undefined);
          }
        }}>
          <option value="">{t("projectChooseMachine")}</option>
          {machine && !onlineRuntime && <option value={machine.id} disabled>
            {t("agentRuntimeOption", { name: machine.machineName, status: runtimeStatusLabel(false) })}
          </option>}
          {[...machines.values()].map(runtime => <option key={runtime.id} value={runtime.id}>
            {t("agentRuntimeOption", { name: runtime.machineName, status: runtimeStatusLabel(true) })}
          </option>)}
        </Select>}
      </Field>}
      {machine && !onlineRuntime && <Callout tone="warning" role="alert">{t("errorRuntimeOffline")}</Callout>}
      {onlineRuntime && browser?.status === "stale" && <Button variant="ghost" className="justify-self-start"
        onClick={() => { void browse(onlineRuntime); }}>{t("projectDirectoryBrowseAgain")}</Button>}
      {onlineRuntime && <div className="flex flex-wrap items-end gap-2">
        <div className="min-w-0 flex-1"><Field label={t("projectDirectoryManualPath")}>
          {control => <Input {...control} value={manualPath} spellCheck={false}
            disabled={add.isPending || browser?.status === "loading"}
            onChange={event => setManualPath(event.target.value)}
            onKeyDown={event => {
              if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
              if (!canSave) {
                event.preventDefault();
                if (absolutePath && !add.isPending && browser?.status !== "loading") {
                  void browse(onlineRuntime, manualPath);
                }
              }
            }} />}
        </Field></div>
        <Button variant="ghost" disabled={!absolutePath || add.isPending || browser?.status === "loading"}
          onClick={() => { void browse(onlineRuntime, manualPath); }}>{t("projectDirectoryBrowsePath")}</Button>
      </div>}
      {online && browser?.status === "loading" && <p role="status" className="text-muted">{t("projectDirectoryBrowsing")}</p>}
      {online && browser?.status === "error" &&
        <RetryCallout message={browser.error} onRetry={() => { void browse(browser.machine, browser.path); }} />}
      {directory && machine && <div className="grid min-w-0 gap-2">
        <nav aria-label={t("projectDirectoryCurrent")} className="wrap-anywhere">
          <code aria-current="location">{directory.currentPath}</code>
        </nav>
        <div className="flex flex-wrap items-center justify-between gap-2">
          {directory.parentPath && directory.parentPath !== directory.currentPath ? (
            <Button variant="ghost" className="justify-self-start" disabled={add.isPending}
              onClick={() => { void browse(machine, directory.parentPath); }}>{t("projectDirectoryParent")}</Button>
          ) : <span />}
          {hiddenCount > 0 && (
            <label className="inline-flex cursor-pointer items-center gap-1.5 text-caption text-muted">
              <Checkbox checked={showHidden} disabled={add.isPending} onChange={event => setShowHidden(event.target.checked)} />
              <span>{t("projectDirectoryShowHidden", { count: hiddenCount })}</span>
            </label>
          )}
        </div>
        {allEntries.length === 0 ? (
          <p className="text-caption text-muted">{t("projectDirectoryEmpty")}</p>
        ) : visibleEntries.length === 0 ? (
          <p className="text-caption text-muted">{t("projectDirectoryOnlyHidden")}</p>
        ) : (
          <ul className="max-h-44 overflow-y-auto divide-y divide-divider rounded-control border border-divider">
            {visibleEntries.map(entry => <li key={entry.path}>
              <Button variant="ghost" className="w-full justify-start text-start wrap-anywhere" disabled={add.isPending}
                onClick={() => { void browse(machine, entry.path); }}>{entry.name}</Button>
            </li>)}
          </ul>
        )}
        {directory.truncated && <p role="status" className="text-caption text-muted">{t("projectDirectoryTruncated")}</p>}
        <Field label={t("projectResourceLabel")}>
          {control => <Input {...control} disabled={add.isPending} placeholder={deriveProjectResourceLabel(directory.currentPath)}
            value={label} onChange={event => setLabel(event.target.value)} />}
        </Field>
        <fieldset className="grid gap-2">
          <legend className="mb-1 text-caption font-medium text-muted">{t("projectDirectoryMode")}</legend>
          <div className="grid gap-2 sm:grid-cols-3">
            {(["in_place", "worktree", "docker_worktree"] as const).map(option => {
              const disabled = add.isPending || (option === "worktree" && !supportsWorktree);
              const checked = effectiveMode === option;
              const copy = modeLabels[option];
              return (
                <label key={option}
                  className={`flex items-start gap-2 rounded-control border p-3 ${disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer"} ${checked ? "border-action bg-info-surface" : "border-divider bg-surface"}`}>
                  <input type="radio" name={modeGroup} value={option} checked={checked} disabled={disabled} className="mt-1 shrink-0"
                    onChange={() => { setModeTouched(true); setMode(option); }} />
                  <span className="grid gap-0.5">
                    <span className="text-caption font-medium text-ink">{t(copy.title)}</span>
                    <span className="text-caption text-muted">{t(copy.hint)}</span>
                  </span>
                </label>
              );
            })}
          </div>
          {!supportsWorktree && <p className="text-caption text-muted">{t("projectWorktreeUnsupportedHint")}</p>}
          {effectiveMode === "docker_worktree" && !supportsDockerSandbox && (
            <p className="text-caption text-warning-ink">{t("projectDockerSandboxUnsupportedHint")}</p>
          )}
          {!directory.isGitRepo && isWorktreeMode(effectiveMode) && (effectiveMode !== "worktree" || supportsWorktree) && (
            <p className="text-caption text-warning-ink">{t("projectWorktreeRequiresGitHint")}</p>
          )}
        </fieldset>
        {effectiveMode === "docker_worktree" && (
          <Field label={t("projectDockerImage")} hint={t("projectDockerImageHint")}>
            {control => <Input {...control} disabled={add.isPending} placeholder="ubuntu:24.04" spellCheck={false}
              value={dockerImage} onChange={event => setDockerImage(event.target.value)} />}
          </Field>
        )}
        {isWorktreeMode(effectiveMode) && (
          <div className="grid gap-3 border-t border-divider pt-3">
            <label className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-3">
              <span className="mt-0.5 flex">
                <Checkbox checked={autoPr} disabled={add.isPending}
                  onChange={event => setAutoPr(event.target.checked)} />
              </span>
              <span className="grid gap-0.5">
                <span className="text-caption font-medium text-ink">{t("projectBatonShip")}</span>
                <span className="text-caption text-muted">{t("projectBatonShipHint")}</span>
              </span>
            </label>
            <Field label={t("projectBaseBranch")}>
              {control => <Input {...control} disabled={add.isPending}
                placeholder={t("projectBaseBranchPlaceholder")}
                value={baseBranch} onChange={event => setBaseBranch(event.target.value)} />}
            </Field>
          </div>
        )}
      </div>}
      {add.isError && <Callout tone="warning" role="alert">{errorMessage(add.error)}</Callout>}
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost" disabled={add.isPending} onClick={onClose}>{t("cancel")}</Button>
        <Button type="submit" disabled={!canSave} loading={add.isPending}>{t("projectChooseCurrentDirectory")}</Button>
      </DialogFooter>
    </DialogForm>
  </Dialog>;
}
