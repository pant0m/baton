import type { AccountScope, WorkspaceApp } from "@baton/core";

/** Whether an app's account policy still allows a grant's account scope. */
export const allowsScope = (policy: AccountScope | "both", scope: WorkspaceApp["agents"][number]["accountScope"]) =>
  scope !== "unknown" && (policy === "both" || policy === scope);
