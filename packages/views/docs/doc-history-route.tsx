"use client";
import { lazy, Suspense } from "react";
import { LoadFeedback } from "../shared/load-feedback";

const DocHistoryView = lazy(() =>
  import("./doc-history-page").then((module) => ({ default: module.DocHistoryPage })),
);

export function DocHistoryPage(props: { docId: string }) {
  return (
    <Suspense fallback={<LoadFeedback queries={[]} />}>
      <DocHistoryView {...props} />
    </Suspense>
  );
}
