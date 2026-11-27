import type { Workflow } from "@baton/core";
import { t } from "../i18n";

export function workflowDisplayName(workflow: Workflow): string {
  return workflow.isDefault ? t("workflowDefaultName") : workflow.name;
}
