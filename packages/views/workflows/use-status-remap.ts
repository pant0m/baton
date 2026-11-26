import { ApiError, type StatusRemap, type StatusUsage } from "@baton/core";
import { useState } from "react";
import { t } from "../i18n";

type RemapDraft<T> = { statuses: readonly StatusUsage[]; input: T; error?: string };

export function useStatusRemap<T extends { remap?: StatusRemap }>() {
  const [remap, setRemap] = useState<RemapDraft<T>>();
  return {
    remap,
    open: (statuses: readonly StatusUsage[], input: T) => setRemap({ statuses, input }),
    close: () => setRemap(undefined),
    apply: (input: T, mapping: StatusRemap): T => ({ ...input, remap: { ...input.remap, ...mapping } }),
    handleError(cause: unknown, input: T) {
      if (!(cause instanceof ApiError)) return false;
      if (cause.code === "steps_in_use" && cause.details && "statuses" in cause.details && cause.details.statuses.length) {
        setRemap({ statuses: cause.details.statuses, input, error: remap ? t("errorStepsInUse") : undefined });
        return true;
      }
      if (remap && cause.code === "validation" && cause.field === "remap") {
        setRemap({ ...remap, error: t("errorRemapInvalid") });
        return true;
      }
      return false;
    },
  };
}
