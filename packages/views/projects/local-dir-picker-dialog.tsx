import {
  getCurrentWorkspaceId, workKeys, type BrowseDirsResponse, type Runtime,
} from "@baton/core";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Button, Callout, Dialog, Field, Input, Select } from "@baton/ui";
import { useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { runtimeStatusLabel, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";

type Machine = Pick<Runtime, "id" | "machineId" | "machineName" | "generation">;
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
  const { id: workspaceId } = useWorkspace();
  const query = useRuntimes();
  const client = useQueryClient();
  const [browser, setBrowser] = useState<BrowseState>();
  const [manualPath, setManualPath] = useState("");
  const [label, setLabel] = useState("");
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
  const canSave = browser?.status === "ready" && !!directory?.currentPath && directory.currentPath === manualPath;
  const absolutePath = /^(?:\/|[a-z]:[\\/]|\\\\)/iu.test(manualPath);

  useLayoutEffect(() => {
    if (!browser || online || browser.status === "stale") return;
    requestSeq.current++;
    selected.current = undefined;
    setBrowser({ seq: requestSeq.current, machine: browser.machine, status: "stale" });
  }, [browser, online]);

  const add = useMutation({
    networkMode: "always",
    mutationFn: ({ seq, machineId, path, label }: { seq: number; machineId: string; path: string; label?: string }) =>
      seq === requestSeq.current && getCurrentWorkspaceId() === workspaceId
        ? api.addProjectResource(projectId, { kind: "local_directory", ref: { machineId, path, mode: "in_place" }, label })
        : Promise.resolve(undefined),
    onSuccess: async (resource, { seq }) => {
      if (!resource) return;
      const filters = { queryKey: workKeys.projectResources(workspaceId, projectId), exact: true };
      await client.cancelQueries(filters);
      await client.invalidateQueries(filters);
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
    add.mutate({
      seq: browser.seq, machineId: machine.machineId, path: directory.currentPath, label: label.trim() || undefined,
    });
  }

  return <Dialog title={t("projectAddLocalDirectory")} busy={add.isPending} onClose={onClose}>
    <form className="grid min-w-0 gap-4" onSubmit={submit}>
      <LoadFeedback queries={[query]} />
      {query.data && machines.size === 0 && <div className="grid gap-1 text-muted">
        <p>{t("projectNoOnlineMachines")}</p>
        <p>{format(t("runtimesStartHint"), { command: "baton daemon start" })}</p>
      </div>}
      {(machines.size > 0 || machine) && <Field label={t("projectMachine")}>
        {control => <Select {...control} value={onlineRuntime?.id ?? machine?.id ?? ""} disabled={add.isPending} onChange={event => {
          const target = [...machines.values()].find(runtime => runtime.id === event.target.value);
          if (target) void browse(target);
          else {
            requestSeq.current++;
            selected.current = undefined;
            add.reset();
            setBrowser(undefined);
          }
        }}>
          <option value="">{t("projectChooseMachine")}</option>
          {machine && !onlineRuntime && <option value={machine.id} disabled>
            {format(t("agentRuntimeOption"), { name: machine.machineName, status: runtimeStatusLabel(false) })}
          </option>}
          {[...machines.values()].map(runtime => <option key={runtime.id} value={runtime.id}>
            {format(t("agentRuntimeOption"), { name: runtime.machineName, status: runtimeStatusLabel(true) })}
          </option>)}
        </Select>}
      </Field>}
      {machine && !onlineRuntime && <Callout tone="warning" role="alert">{t("errorRuntimeOffline")}</Callout>}
      {onlineRuntime && browser?.status === "stale" && <Button variant="ghost" className="justify-self-start"
        onClick={() => { void browse(onlineRuntime); }}>{t("projectDirectoryBrowseAgain")}</Button>}
      {onlineRuntime && <div className="flex flex-wrap items-end gap-2">
        <div className="min-w-0 flex-1"><Field label={t("projectDirectoryManualPath")}>
          {control => <Input {...control} value={manualPath} spellCheck={false}
            disabled={add.isPending || browser?.status === "loading"} onChange={event => setManualPath(event.target.value)} />}
        </Field></div>
        <Button variant="ghost" disabled={!absolutePath || add.isPending || browser?.status === "loading"}
          onClick={() => { void browse(onlineRuntime, manualPath); }}>{t("projectDirectoryBrowsePath")}</Button>
      </div>}
      {online && browser?.status === "loading" && <p role="status" className="text-muted">{t("projectDirectoryBrowsing")}</p>}
      {online && browser?.status === "error" && <div className="grid justify-items-start gap-2">
        <Callout tone="warning" role="alert">{browser.error}</Callout>
        <Button variant="ghost" onClick={() => { void browse(browser.machine, browser.path); }}>{t("retry")}</Button>
      </div>}
      {directory && machine && <div className="grid min-w-0 gap-2">
        <nav aria-label={t("projectDirectoryCurrent")} className="wrap-anywhere">
          <code aria-current="location">{directory.currentPath}</code>
        </nav>
        {directory.parentPath && directory.parentPath !== directory.currentPath &&
          <Button variant="ghost" className="justify-self-start" disabled={add.isPending}
            onClick={() => { void browse(machine, directory.parentPath); }}>{t("projectDirectoryParent")}</Button>}
        {directory.entries.length > 0 ? <ul className="max-h-52 overflow-y-auto divide-y divide-divider rounded-control border border-divider">
          {directory.entries.map(entry => <li key={entry.path}>
            <Button variant="ghost" className="w-full justify-start text-start wrap-anywhere" disabled={add.isPending}
              onClick={() => { void browse(machine, entry.path); }}>{entry.name}</Button>
          </li>)}
        </ul> : <p className="text-caption text-muted">{t("projectDirectoryEmpty")}</p>}
        {directory.truncated && <p role="status" className="text-caption text-muted">{t("projectDirectoryTruncated")}</p>}
        <Field label={t("projectResourceLabel")}>
          {control => <Input {...control} disabled={add.isPending} value={label} onChange={event => setLabel(event.target.value)} />}
        </Field>
      </div>}
      {add.isError && <Callout tone="warning" role="alert">{errorMessage(add.error)}</Callout>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={!canSave} loading={add.isPending}>{t("projectChooseCurrentDirectory")}</Button>
        <Button variant="ghost" disabled={add.isPending} onClick={onClose}>{t("cancel")}</Button>
      </div>
    </form>
  </Dialog>;
}
