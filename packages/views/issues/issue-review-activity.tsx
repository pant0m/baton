import { issueReviewsQuery, resolveIssueWorkflow, workflowsQueryOptions, type Agent,
  type IssueDetail, type Member, type ProjectListItem, type Status,
} from "@baton/core";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, useEffect, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { IssueDisclosure } from "./issue-section";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const IssueReviewPanel = lazy(() => import("./issue-reviews").then(module => ({ default: module.IssueReviewPanel })));

export type ReviewActivity = {
  pending?: ReactNode;
  history?: ReactNode;
  openRound: (id: string) => void;
};

function ScrollToReview({ round }: { round: string }) {
  useEffect(() => {
    const target = document.getElementById(`review-${round}`);
    if (!target) return;
    const details = target.closest("details");
    if (details) details.open = true;
    const focus = details?.querySelector("summary") ?? target;
    if (focus === target) target.tabIndex = -1;
    focus.focus({ preventScroll: true });
    target.scrollIntoView?.({ block: "start" });
  }, [round]);
  return null;
}

export function useIssueReviewActivity(issue: IssueDetail, references: {
  statuses: readonly Status[]; members: readonly Member[]; agents?: readonly Agent[]; projects: readonly ProjectListItem[];
}, apiBase: string): ReviewActivity {
  const api = useApi();
  const { id } = useWorkspace();
  const guest = useIsGuest();
  const { me } = useAuth();
  const { data } = useQuery({ ...issueReviewsQuery(api, id, issue.id), enabled: !guest });
  const { data: workflows } = useQuery(workflowsQueryOptions(api, id));
  const issueTypes = useWorkspaceIssueTypes().data?.issueTypes;
  const project = references.projects.find(item => item.id === issue.projectId);
  const workflow = resolveIssueWorkflow({ ...issue, project }, workflows?.workflows, issueTypes);
  const hasGate = workflow.steps?.some(step => step.requiresReview);
  const pending = data?.reviews.find(round => round.state === "pending");
  const assigned = pending?.reviewerId === me.user.id;
  const [open, setOpen] = useState(false);
  const [round, setRound] = useState<string>();
  function openRound(id: string) {
    setRound(id);
    setOpen(true);
  }
  useEffect(() => {
    function openHash() {
      const hash = window.location.hash;
      if (hash.startsWith("#review-")) openRound(hash.slice("#review-".length));
    }
    openHash();
    window.addEventListener("hashchange", openHash);
    return () => window.removeEventListener("hashchange", openHash);
  }, []);

  if (!hasGate && !data?.reviews.length) return { openRound };
  const status = pending ? t(assigned ? "issueReviewAssignedToYou" : "reviewPending") : undefined;
  const label = t(!pending && data?.reviews.length ? "issueReviewHistory" : "reviewTitle");
  const card = <section aria-label={t("reviewTitle")} className={pending ? `grid min-w-0 gap-2 rounded-panel border p-1.5 ${
    assigned ? "border-info-ink/30 bg-info-surface" : "border-divider bg-surface"
  }` : "min-w-0 border-t border-divider pt-2"}>
    <IssueDisclosure label={label} description={status} open={open} onToggle={() => {
      if (open) setRound(undefined);
      setOpen(!open);
    }} summary={status && <Badge tone={assigned ? "info" : "neutral"}>{status}</Badge>}>
      <IssueReviewPanel issue={issue} statuses={references.statuses} members={references.members} agents={references.agents} apiBase={apiBase} embedded />
      {round && <ScrollToReview round={round} />}
    </IssueDisclosure>
  </section>;
  return pending ? { pending: card, openRound } : { history: card, openRound };
}
