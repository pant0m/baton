import type { ReactNode } from "react";

export function Callout({ tone = "info", role, children }: {
  tone?: "info" | "warning";
  role?: "status" | "alert";
  children: ReactNode;
}) {
  const appearance = tone === "info" ? "bg-info-surface text-ink" : "bg-warning-surface text-warning-ink";
  return <div role={role} className={`rounded-control px-4 py-3 text-body ${appearance}`}>{children}</div>;
}
