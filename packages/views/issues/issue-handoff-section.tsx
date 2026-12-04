import type { ComponentProps } from "react";
import { IssueStatusHandoffSwimlane } from "./issue-handoff-swimlane";
import { IssueWorkflowProgress } from "./issue-workflow-progress";

export default function IssueHandoffSection(props: ComponentProps<typeof IssueStatusHandoffSwimlane>) {
  return <div className="grid min-w-0 gap-3 pb-2">
    <IssueWorkflowProgress issue={props.issue} statuses={props.statuses} />
    <IssueStatusHandoffSwimlane {...props} />
  </div>;
}
