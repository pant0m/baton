import type { ReactNode } from "react";

export function Badge({ children }: { children: ReactNode }) {
  return <span className="inline-flex rounded-control bg-info-surface px-2 py-0.5 text-caption text-ink">{children}</span>;
}
