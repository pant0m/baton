"use client";

import {
  useDeleteModelPricingMutation, useModelPricing, useUpsertModelPricingMutation, type ModelPricing,
} from "@baton/core";
import {
  Button, Callout, DataTable, Dialog, DialogBody, DialogFooter, Field, Input, TableBody, TableCell,
  TableHead, TableHeaderCell, TableRow,
} from "@baton/ui";
import { useState, type FormEvent } from "react";
import { formatUsd, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";

function parseNonNegativeRate(raw: string): number | null {
  const trimmed = raw.trim();
  if (trimmed === "") return 0;
  const num = Number(trimmed);
  if (!Number.isFinite(num) || num < 0) return null;
  return num;
}

export function ModelPricingDialog({ onClose }: { onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const pricingQuery = useModelPricing(api, workspace.id);
  const upsertMutation = useUpsertModelPricingMutation(api, workspace.id);
  const deleteMutation = useDeleteModelPricingMutation(api, workspace.id);

  const [provider, setProvider] = useState("");
  const [model, setModel] = useState("");
  const [inputRate, setInputRate] = useState("");
  const [outputRate, setOutputRate] = useState("");
  const [cacheReadRate, setCacheReadRate] = useState("0");
  const [cacheWriteRate, setCacheWriteRate] = useState("0");
  const [formError, setFormError] = useState<string | null>(null);

  const pricings = pricingQuery.data?.pricings ?? [];
  const busy = upsertMutation.isPending || deleteMutation.isPending;

  function loadForEdit(item: ModelPricing) {
    setProvider(item.provider);
    setModel(item.model);
    setInputRate(String(item.inputPer1m));
    setOutputRate(String(item.outputPer1m));
    setCacheReadRate(String(item.cacheReadPer1m));
    setCacheWriteRate(String(item.cacheWritePer1m));
    setFormError(null);
  }

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const cleanProvider = provider.trim();
    const cleanModel = model.trim();
    const inVal = inputRate.trim() === "" ? null : parseNonNegativeRate(inputRate);
    const outVal = outputRate.trim() === "" ? null : parseNonNegativeRate(outputRate);
    const crVal = parseNonNegativeRate(cacheReadRate);
    const cwVal = parseNonNegativeRate(cacheWriteRate);

    if (!cleanProvider || !cleanModel || inVal === null || outVal === null || crVal === null || cwVal === null) {
      setFormError(t("modelPricingValidationError"));
      return;
    }

    setFormError(null);
    upsertMutation.mutate(
      {
        provider: cleanProvider,
        model: cleanModel,
        inputPer1m: inVal,
        outputPer1m: outVal,
        cacheReadPer1m: crVal,
        cacheWritePer1m: cwVal,
      },
      {
        onSuccess: () => {
          setProvider("");
          setModel("");
          setInputRate("");
          setOutputRate("");
          setCacheReadRate("0");
          setCacheWriteRate("0");
        },
      },
    );
  }

  return (
    <Dialog title={t("modelPricingDialogTitle")} size="lg" busy={busy} onClose={onClose}>
      <DialogBody>
        <div className="grid gap-4">
          <p className="text-caption text-muted">{t("modelPricingIntro")}</p>
          <LoadFeedback queries={[pricingQuery]} />
          {upsertMutation.isError && (
            <Callout tone="warning" role="alert">{errorMessage(upsertMutation.error)}</Callout>
          )}
          {deleteMutation.isError && (
            <Callout tone="warning" role="alert">{errorMessage(deleteMutation.error)}</Callout>
          )}

          {pricingQuery.data && (
            pricings.length === 0 ? (
              <p className="rounded-control border border-dashed border-divider px-3.5 py-4 text-center text-caption text-muted">
                {t("modelPricingEmpty")}
              </p>
            ) : (
              <DataTable>
                <TableHead>
                  <TableHeaderCell>{t("modelPricingColProvider")}</TableHeaderCell>
                  <TableHeaderCell>{t("modelPricingColModel")}</TableHeaderCell>
                  <TableHeaderCell align="end">{t("modelPricingColInput")}</TableHeaderCell>
                  <TableHeaderCell align="end">{t("modelPricingColOutput")}</TableHeaderCell>
                  <TableHeaderCell align="end">{t("modelPricingColCacheRead")}</TableHeaderCell>
                  <TableHeaderCell align="end">{t("modelPricingColCacheWrite")}</TableHeaderCell>
                  <TableHeaderCell align="end"><span className="sr-only">{t("runtimeActions")}</span></TableHeaderCell>
                </TableHead>
                <TableBody>
                  {pricings.map(item => (
                    <TableRow key={item.id}>
                      <TableCell className="font-mono text-caption">{item.provider}</TableCell>
                      <TableHeaderCell scope="row" className="font-mono text-caption font-medium">
                        {item.model}
                      </TableHeaderCell>
                      <TableCell numeric>{formatUsd(item.inputPer1m)}</TableCell>
                      <TableCell numeric>{formatUsd(item.outputPer1m)}</TableCell>
                      <TableCell numeric>{formatUsd(item.cacheReadPer1m)}</TableCell>
                      <TableCell numeric>{formatUsd(item.cacheWritePer1m)}</TableCell>
                      <TableCell align="end" className="whitespace-nowrap">
                        <div className="inline-flex items-center gap-1">
                          <Button variant="ghost" size="sm" onClick={() => loadForEdit(item)}>
                            {t("modelPricingEdit")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            className="text-danger-ink! hover:bg-danger-surface!"
                            disabled={busy}
                            onClick={() => deleteMutation.mutate(item.id)}
                          >
                            {t("modelPricingDelete")}
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </DataTable>
            )
          )}

          <form onSubmit={handleSubmit} className="grid gap-3 rounded-panel border border-divider bg-surface-subtle/40 p-3.5">
            <h3 className="text-control font-semibold text-ink">{t("modelPricingFormTitle")}</h3>
            {formError && <Callout tone="warning" role="alert">{formError}</Callout>}
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("modelPricingColProvider")}>
                {props => (
                  <Input
                    {...props}
                    value={provider}
                    placeholder={t("modelPricingProviderPlaceholder")}
                    onChange={event => setProvider(event.target.value)}
                  />
                )}
              </Field>
              <Field label={t("modelPricingColModel")}>
                {props => (
                  <Input
                    {...props}
                    value={model}
                    placeholder={t("modelPricingModelPlaceholder")}
                    onChange={event => setModel(event.target.value)}
                  />
                )}
              </Field>
            </div>
            <div className="grid gap-3 sm:grid-cols-4">
              <Field label={t("modelPricingColInput")}>
                {props => (
                  <Input
                    {...props}
                    type="number"
                    step="any"
                    min="0"
                    value={inputRate}
                    onChange={event => setInputRate(event.target.value)}
                  />
                )}
              </Field>
              <Field label={t("modelPricingColOutput")}>
                {props => (
                  <Input
                    {...props}
                    type="number"
                    step="any"
                    min="0"
                    value={outputRate}
                    onChange={event => setOutputRate(event.target.value)}
                  />
                )}
              </Field>
              <Field label={t("modelPricingColCacheRead")}>
                {props => (
                  <Input
                    {...props}
                    type="number"
                    step="any"
                    min="0"
                    value={cacheReadRate}
                    onChange={event => setCacheReadRate(event.target.value)}
                  />
                )}
              </Field>
              <Field label={t("modelPricingColCacheWrite")}>
                {props => (
                  <Input
                    {...props}
                    type="number"
                    step="any"
                    min="0"
                    value={cacheWriteRate}
                    onChange={event => setCacheWriteRate(event.target.value)}
                  />
                )}
              </Field>
            </div>
            <div className="flex justify-end">
              <Button type="submit" loading={upsertMutation.isPending}>
                {t("modelPricingSave")}
              </Button>
            </div>
          </form>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="secondary" onClick={onClose} disabled={busy}>
          {t("close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
