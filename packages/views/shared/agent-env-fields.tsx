import { Button, Field, Input } from "@baton/ui";
import { t } from "../i18n";

export type EnvRow =
  | { id: string; key: string; existing: true; value?: string | null }
  | { id: string; key: string; existing: false; value: string };

export function AgentEnvFields({ rows, change, add, headers = false }: {
  rows: readonly EnvRow[];
  change: (rows: EnvRow[]) => void;
  add: () => void;
  headers?: boolean;
}) {
  function replace(updated: EnvRow) {
    change(rows.map(row => row.id === updated.id ? updated : row));
  }

  const hasExisting = rows.some(row => row.existing);

  return (
    <fieldset className="grid gap-3 border-t border-divider pt-3">
      <legend className="pr-2 font-medium">{t(headers ? "mcpHeaders" : "agentEnvVars")}</legend>
      {hasExisting && <p className="text-caption text-muted">{t("agentEnvHint")}</p>}
      {rows.map(row => (
        <div key={row.id} className="grid gap-2">
          {row.existing ? (
            <div className="flex flex-wrap items-center gap-x-3">
              <code className="min-w-0 wrap-anywhere">{row.key}</code>
              <span className="text-caption text-muted">
                {t(row.value === null ? "agentEnvWillClear" : row.value === undefined ? "agentEnvConfigured" : "agentEnvWillReplace")}
              </span>
              {row.value === undefined ? (
                <>
                  <Button variant="ghost" aria-label={t("agentEnvReplaceNamed", { key: row.key })}
                    onClick={() => replace({ ...row, value: "" })}>{t("agentEnvReplace")}</Button>
                  <Button variant="ghost" aria-label={t("agentEnvClearNamed", { key: row.key })}
                    onClick={() => replace({ ...row, value: null })}>{t("agentEnvClear")}</Button>
                </>
              ) : (
                <Button variant="ghost" aria-label={t("agentEnvUndoNamed", { key: row.key })}
                  onClick={() => replace({ ...row, value: undefined })}>{t("agentEnvUndo")}</Button>
              )}
            </div>
          ) : (
            <Field label={t(headers ? "mcpHeaderKey" : "agentEnvKey")}>
              {control => <Input {...control} required autoComplete="off" spellCheck={false} value={row.key}
                onChange={event => replace({ ...row, key: event.target.value })} />}
            </Field>
          )}
          {typeof row.value === "string" && (
            <Field label={row.existing ? t("agentEnvValueNamed", { key: row.key }) : t(headers ? "mcpHeaderValue" : "agentEnvValue")}>
              {control => <Input {...control} type="password" autoComplete="new-password" value={row.value ?? ""}
                onChange={event => replace({ ...row, value: event.target.value })} />}
            </Field>
          )}
          {!row.existing && <Button variant="ghost" className="justify-self-start"
            onClick={() => change(rows.filter(item => item.id !== row.id))}>{t(headers ? "mcpHeaderRemove" : "agentEnvRemove")}</Button>}
        </div>
      ))}
      <Button variant="ghost" className="justify-self-start" onClick={add}>{t(headers ? "mcpHeaderAdd" : "agentEnvAdd")}</Button>
    </fieldset>
  );
}
