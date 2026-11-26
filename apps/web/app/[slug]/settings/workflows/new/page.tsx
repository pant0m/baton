import { WorkflowEditor } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("workflowNew") };

export default function NewWorkflow() {
  return <WorkflowEditor />;
}
