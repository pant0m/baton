import { PageTitle } from "../../../../platform/page-title";
import { RunComparePage } from "@baton/views/runs/run-compare-page";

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
  return <><PageTitle message="runCompareTitle" /><RunComparePage leftRunId={firstParam(left)} rightRunId={firstParam(right)} /></>;
}
