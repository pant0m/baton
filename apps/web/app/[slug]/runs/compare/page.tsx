import { RunComparePage } from "@baton/views/runs/run-compare-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("runCompareTitle") };

function firstParam(value: string | string[] | undefined): string | undefined {
  if (Array.isArray(value)) return value[0];
  return value;
}

export default async function RunCompare({
  searchParams,
}: {
  searchParams: Promise<{ left?: string | string[]; right?: string | string[] }>;
}) {
  const { left, right } = await searchParams;
  return <RunComparePage leftRunId={firstParam(left)} rightRunId={firstParam(right)} />;
}
