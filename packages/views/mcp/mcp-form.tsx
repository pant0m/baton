import type { AgentPrivateMCPServer, CreateAgentPrivateMCPInput, MCPServer, MCPTransport, UpdateAgentPrivateMCPInput } from "@baton/core";
import { Button, Callout, Checkbox, Dialog, Field, Input, Select, Textarea } from "@baton/ui";
import { useRef, useState, type FormEvent } from "react";
import { AgentEnvFields, type EnvRow } from "../shared/agent-env-fields";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";

function parseTransport(value: string | undefined): MCPTransport {
  if (value === "http" || value === "sse") return value;
  return "stdio";
}

function configuredKeys(server: MCPServer | AgentPrivateMCPServer | undefined, transport: MCPTransport): EnvRow[] {
  if (!server || server.transport !== transport) return [];
  const keys = transport === "stdio" ? server.envKeys : server.headerKeys;
  return keys.map(key => ({ id: `existing:${key}`, key, existing: true }));
}

type MCPSave =
  | { kind: "create"; input: CreateAgentPrivateMCPInput }
  | { kind: "edit"; id: string; input: UpdateAgentPrivateMCPInput };

export function MCPForm({ server: initialServer, isPrivate = false, save, onClose }: {
  server?: MCPServer | AgentPrivateMCPServer;
  isPrivate?: boolean;
  save: (submission: MCPSave) => Promise<unknown>;
  onClose: () => void;
}) {
  const [server] = useState(initialServer);
  const [transport, setTransport] = useState<MCPTransport>(parseTransport(server?.transport));
  const [args, setArgs] = useState<{ id: number; value: string }[]>([]);
  const [replaceArgs, setReplaceArgs] = useState(false);
  const [replaceCwd, setReplaceCwd] = useState(false);
  const [rows, setRows] = useState(() => configuredKeys(server, transport));
  const nextId = useRef(0);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const keepsTransport = server?.transport === transport;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    setError(undefined);
    const form = new FormData(event.currentTarget);
    const command = String(form.get("command") ?? "");
    const url = String(form.get("url") ?? "").trim();
    const keys = rows.map(row => row.key.trim());
    const isRemote = transport === "http" || transport === "sse";
    const keyPattern = isRemote ? /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/u : /^[A-Za-z_][A-Za-z0-9_]*$/u;
    if (keys.some(key => !keyPattern.test(key))) {
      setError(t(isRemote ? "mcpHeaderInvalid" : "agentEnvKeyInvalid"));
      return;
    }
    if (new Set(keys.map(key => isRemote ? key.toLowerCase() : key)).size !== keys.length) {
      setError(t(isRemote ? "mcpHeaderDuplicate" : "agentEnvKeyDuplicate"));
      return;
    }
    const patch = Object.fromEntries(rows.flatMap((row, index) =>
      row.value === undefined ? [] : [[keys[index], row.value] as const]));
    const values = Object.keys(patch).length ? patch : undefined;
    const initialEnabled = server && "enabled" in server ? server.enabled : true;
    const fields = {
      name: String(form.get("name")).trim(),
      description: String(form.get("description")),
      ...(isPrivate && { enabled: form.has("enabled") }),
    };
    const stdio = {
      args: !keepsTransport || replaceArgs ? args.map(arg => arg.value) : undefined,
      cwd: !keepsTransport || replaceCwd ? String(form.get("cwd") ?? "") : undefined,
      env: values,
    };
    setPending(true);
    try {
      if (server) {
        await save({ kind: "edit", id: server.id, input: {
          name: fields.name !== server.name ? fields.name : undefined,
          description: fields.description !== server.description.replace(/\r\n?/g, "\n") ? fields.description : undefined,
          enabled: fields.enabled !== initialEnabled ? fields.enabled : undefined,
          transport: !keepsTransport ? transport : undefined,
          ...(isRemote ? { url: url || undefined, headers: values } : { command: command || undefined, ...stdio }),
        } });
      } else {
        await save({ kind: "create", input: transport === "http"
          ? { ...fields, transport: "http", url, headers: values }
          : transport === "sse"
            ? { ...fields, transport: "sse", url, headers: values }
            : { ...fields, transport: "stdio", command, ...stdio } });
      }
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog title={t(server ? "mcpEdit" : "mcpCreate")} busy={pending} onClose={onClose}>
      <form onSubmit={event => { void submit(event); }}>
        <fieldset disabled={pending} className="grid min-w-0 gap-4">
          <Field label={t("mcpName")}>
            {control => <Input {...control} name="name" required autoFocus defaultValue={server?.name} pattern="[A-Za-z0-9_\-]{1,64}" />}
          </Field>
          <Field label={t("agentDescription")}>
            {control => <Textarea {...control} name="description" defaultValue={server?.description} />}
          </Field>
          <Field label={t("mcpTransport")}>
            {control => <Select {...control} value={transport} onChange={event => {
              const next = parseTransport(event.target.value);
              setTransport(next);
              setRows(configuredKeys(server, next));
              setArgs([]);
              setReplaceArgs(false);
              setReplaceCwd(false);
            }}>
              <option value="stdio">stdio</option>
              <option value="http">http</option>
              <option value="sse">sse</option>
            </Select>}
          </Field>
          {server && !keepsTransport && <Callout tone="warning">{t("mcpTransportWarning")}</Callout>}
          {transport === "stdio" ? <>
            <Field label={t("mcpCommand")} hint={keepsTransport ? t("mcpKeepStored") : undefined}>
              {control => <Input {...control} key="command" name="command" type="password" autoComplete="new-password" required={!keepsTransport} />}
            </Field>
            <fieldset className="grid min-w-0 gap-3">
              <legend className="font-medium">{t("mcpArgs")}</legend>
              {keepsTransport && <label className="flex items-center gap-2">
                <Checkbox checked={replaceArgs} onChange={event => setReplaceArgs(event.target.checked)} />{t("mcpReplaceArgs")}
              </label>}
              {(!keepsTransport || replaceArgs) && <>
                {args.map((arg, index) => (
                  <div key={arg.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
                    <Field label={t("agentArgNumber", { number: index + 1 })}>
                      {control => <Input {...control} value={arg.value} type="password" autoComplete="new-password" spellCheck={false}
                        onChange={event => setArgs(args.map(item => item.id === arg.id ? { ...item, value: event.target.value } : item))} />}
                    </Field>
                    <Button variant="ghost" aria-label={t("agentArgRemoveNumber", { number: index + 1 })}
                      onClick={() => setArgs(args.filter(item => item.id !== arg.id))}>{t("agentArgRemove")}</Button>
                  </div>
                ))}
                <Button variant="ghost" className="justify-self-start" disabled={args.length >= 64}
                  onClick={() => setArgs([...args, { id: nextId.current++, value: "" }])}>{t("agentArgAdd")}</Button>
              </>}
            </fieldset>
            {keepsTransport && <label className="flex items-center gap-2">
              <Checkbox checked={replaceCwd} onChange={event => setReplaceCwd(event.target.checked)} />{t("mcpReplaceCwd")}
            </label>}
            {(!keepsTransport || replaceCwd) && <Field label={t("mcpCwd")}>
              {control => <Input {...control} name="cwd" autoComplete="off" spellCheck={false} />}
            </Field>}
          </> : (
            <Field label={t("mcpUrl")} hint={keepsTransport ? t("mcpKeepStored") : undefined}>
              {control => <Input {...control} key="url" name="url" type="password" autoComplete="new-password" required={!keepsTransport} />}
            </Field>
          )}
          <AgentEnvFields rows={rows} change={setRows} headers={transport === "http" || transport === "sse"}
            add={() => setRows([...rows, { id: `new:${nextId.current++}`, key: "", existing: false, value: "" }])} />
          {isPrivate && <label className="flex items-center gap-2">
            <Checkbox name="enabled" defaultChecked={server && "enabled" in server ? server.enabled : true} />
            {t("bindingEnabled")}
          </label>}
          {error && <Callout tone="warning" role="alert">{error}</Callout>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" loading={pending}>{t("save")}</Button>
            <Button variant="ghost" onClick={onClose}>{t("cancel")}</Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  );
}
