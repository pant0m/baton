import type { ReactNode } from "react";

export function IssueList({ children }: { children: ReactNode }) {
  return <div data-issue-list="" className="grid min-w-0 gap-4">{children}</div>;
}
