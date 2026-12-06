import { summarizePluginHooks } from "@baton/core";
import { Badge } from "@baton/ui";
import { useId } from "react";
import { t } from "../i18n";

export function PluginHookSummary({ hooksJson }: { hooksJson: Record<string, unknown> | undefined }) {
  const commandsId = useId();
  const instructionsId = useId();
  const { commands, instructions } = summarizePluginHooks(hooksJson ?? {});
  if (commands.length === 0 && instructions.length === 0) return null;
  return (
    <div className="grid gap-2 text-caption">
      <div className="grid gap-1">
        <p id={commandsId} className="font-medium text-muted">{t("pluginHooksCommands")}</p>
        {commands.length > 0 ? (
          <ul aria-labelledby={commandsId} className="grid gap-1">
            {commands.map((hook, index) => (
              <li key={`${hook.event}-${index}`} className="flex min-w-0 flex-wrap items-center gap-1.5">
                <code className="rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-ink wrap-anywhere">{hook.command}</code>
                <span className="text-muted">{hook.event}</span>
              </li>
            ))}
          </ul>
        ) : <p className="text-muted">{t("pluginHooksNoCommands")}</p>}
      </div>
      {instructions.length > 0 && (
        <div className="grid gap-1">
          <p id={instructionsId} className="font-medium text-muted">{t("pluginHooksInstructions")}</p>
          <ul aria-labelledby={instructionsId} className="grid gap-1">
            {instructions.map((hook, index) => (
              <li key={`${hook.event}-${index}`} className="flex min-w-0 flex-wrap items-center gap-1.5">
                <span className="text-ink wrap-anywhere">{hook.text || hook.event}</span>
                {hook.requiresCheck && <Badge tone="warning">{t("pluginHooksRequiresCheck")}</Badge>}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
