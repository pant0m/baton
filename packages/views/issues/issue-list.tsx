import type { ReactNode } from "react";

export function IssueList({ children }: { children: ReactNode }) {
  return <div className="grid min-w-0 gap-4">{children}</div>;
}
