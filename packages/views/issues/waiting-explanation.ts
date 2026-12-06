import type { IssueDependencies } from "@baton/core";

export type WaitingStart = "auto" | "cancelled" | "manual" | "none";

export interface WaitingExplanation {
  total: number;
  done: number;
  open: IssueDependencies["waitingOn"];
  start: WaitingStart;
}

// A cancelled prerequisite never counts as done, so a held start stays held
// until someone removes that dependency.
export function waitingExplanation(
  dependencies: Pick<IssueDependencies, "waitingOn" | "startHeld">,
  startDeferred: boolean,
): WaitingExplanation {
  const open = dependencies.waitingOn.filter(row => row.state !== "satisfied");
  const cancelled = open.some(row => row.state === "cancelled");
  const start: WaitingStart = startDeferred ? "manual"
    : !dependencies.startHeld ? "none"
      : cancelled ? "cancelled" : "auto";
  return { total: dependencies.waitingOn.length, done: dependencies.waitingOn.length - open.length, open, start };
}
