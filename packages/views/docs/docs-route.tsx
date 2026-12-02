"use client";
import { lazy, Suspense } from "react";
import { LoadFeedback } from "../shared/load-feedback";

const DocumentLibrary = lazy(() =>
  import("./docs-page").then((module) => ({ default: module.DocsPage })),
);

export function DocsPage(props: { selectedDocId?: string }) {
  return (
    <Suspense fallback={<LoadFeedback queries={[]} />}>
      <DocumentLibrary {...props} />
    </Suspense>
  );
}
