import { paths, useFallbackRunInput, useRunInputs, type RunInput, type RunInputStatus } from "@baton/core";
import { Badge, Button, Callout, type BadgeTone } from "@baton/ui";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { LoadFeedback } from "../settings/settings-controls";

const labels = {
  pending: "runInputPending",
  delivered: "runInputDelivered",
  failed: "runInputFailed",
  uncertain: "runInputUncertain",
  fallback_queued: "runInputFallbackQueued",
  superseded: "runInputSuperseded",
} as const satisfies Record<Exclude<RunInputStatus, "unknown">, Parameters<typeof tCollab>[0]>;

const tones = {
  pending: "info",
  delivered: "success",
  failed: "danger",
  uncertain: "warning",
  fallback_queued: "neutral",
  superseded: "neutral",
  unknown: "neutral",
} as const satisfies Record<RunInputStatus, BadgeTone>;

function RecoverInput({ input }: { input: RunInput }) {
  const fallback = useFallbackRunInput(useApi(), useWorkspace().id);
  return <>
    <Button variant="ghost" loading={fallback.isPending} onClick={() => fallback.mutate({ runId: input.runId, inputId: input.id })}>
      {tCollab(input.status === "failed" ? "runInputFallbackFailed" : "runInputFallbackUncertain")}
    </Button>
    {fallback.isError && <Callout tone="warning" role="alert">{errorMessage(fallback.error)}</Callout>}
  </>;
}

export function RunInputs({ runId, slug }: { runId: string; slug: string }) {
  const query = useRunInputs(useApi(), useWorkspace().id, runId);
  const inputs = query.data?.inputs;

  return <section className="grid min-w-0 gap-3 border-t border-divider pt-5">
    <h2 className="text-heading font-semibold">{tCollab("runInputs")}</h2>
    <LoadFeedback queries={[query]} />
    {inputs && (inputs.length ? <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface px-4 shadow-(--shadow-card)">
      {inputs.map(input => <li key={input.id} className="grid min-w-0 gap-2 py-3">
        <p className="whitespace-pre-wrap wrap-anywhere">{input.body}</p>
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={tones[input.status]}>{input.status === "unknown" ? t("runUnknown") : tCollab(labels[input.status])}</Badge>
          {input.status === "fallback_queued" && input.fallbackRunId && <NavigationLink href={paths.run(slug, input.fallbackRunId)}>
            {t("runViewLogs")}
          </NavigationLink>}
          {input.kind === "steer_comment" && (input.status === "failed" || input.status === "uncertain") && <RecoverInput input={input} />}
        </div>
      </li>)}
    </ul> : <p className="text-muted">{tCollab("runInputsEmpty")}</p>)}
  </section>;
}
