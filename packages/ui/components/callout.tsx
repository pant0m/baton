import type { AriaAttributes, ReactNode } from "react";
import { inlineRevealClassName } from "./motion";

export type CalloutTone = "info" | "success" | "warning" | "danger";

const toneClassNames: Record<CalloutTone, string> = {
  info: "border-info-ink/15 bg-info-surface text-info-ink",
  success: "border-success-ink/20 bg-success-surface text-success-ink",
  warning: "border-warning-ink/20 bg-warning-surface text-warning-ink",
  danger: "border-danger-ink/20 bg-danger-surface text-danger-ink",
};

export function Callout({ tone = "info", role, children, ...live }: Pick<AriaAttributes, "aria-live"> & {
  tone?: CalloutTone;
  role?: "status" | "alert";
  children: ReactNode;
}) {
  return <div role={role} {...live} className={`rounded-panel border px-3.5 py-2.5 text-control leading-5 ${inlineRevealClassName} ${toneClassNames[tone]}`}>{children}</div>;
}
