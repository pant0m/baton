import type { Runtime } from "@baton/core";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { runtimeConcurrencyNote } from "./agent-fields";

const runtime = (maxConcurrency: number) => ({ maxConcurrency }) as Runtime;

test.each([
  { value: "6", runtime: runtime(2), note: t("agentConcurrencyRuntimeLimit", { limit: 2 }) },
  { value: "3", runtime: runtime(2), note: t("agentConcurrencyRuntimeLimit", { limit: 2 }) },
  { value: "50", runtime: runtime(16), note: t("agentConcurrencyRuntimeLimit", { limit: 16 }) },
  { value: "2", runtime: runtime(2), note: undefined },
  { value: "1", runtime: runtime(2), note: undefined },
  { value: "6", runtime: runtime(6), note: undefined },
  { value: "6", runtime: runtime(20), note: undefined },
  { value: "6", runtime: undefined, note: undefined },
  { value: "", runtime: runtime(2), note: undefined },
  { value: "many", runtime: runtime(2), note: undefined },
  { value: "2.5", runtime: runtime(2), note: undefined },
])("the runtime limit note for agent value $value and runtime $runtime", ({ value, runtime, note }) => {
  expect(runtimeConcurrencyNote(value, runtime)).toBe(note);
});
