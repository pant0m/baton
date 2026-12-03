import type { Activity, Run } from "@baton/core";
import { lazy, Suspense, type ReactNode } from "react";
import { t } from "../i18n";
import { isActiveRun } from "../runs/run-display";
import type { TimelineThread } from "./build-timeline";
import { CommentThread, NewComment, type CommentContext } from "./comment-thread";

const CommentRunActivity = lazy(() => import("./comment-run-activity"));

export function IssueCommentRunThread({ row, openLog, renderActivity, retryableId, ...context }: CommentContext & {
  row: TimelineThread; openLog: (run: Run) => void; renderActivity: (activity: Activity) => ReactNode; retryableId?: string;
}) {
  if (row.runs.length === 0) return <CommentThread {...context} root={row.root} replies={row.replies} />;
  const newestAgentReply = row.replies.filter(reply => reply.author.type === "agent" && !reply.deleted).at(-1);
  const replyTarget = newestAgentReply?.id ?? (row.root?.deleted ? undefined : row.root?.id) ?? row.replies[0]?.id;
  return <CommentThread {...context} root={row.root} replies={row.replies}
    afterComment={comment => row.runs
      .filter(run => run.triggerCommentId === comment.id)
      .filter(run => run.id === retryableId ||
        isActiveRun(run.status) && !row.replies.some(reply => reply.sourceRunId === run.id && reply.author.type === "agent"))
      .map(run => <Suspense key={run.id} fallback={null}>
        <CommentRunActivity run={run} agents={context.agents} onOpenFullLog={() => openLog(run)} retry={run.id === retryableId} />
      </Suspense>)}
    footer={<>
      {row.activities.length > 0 && <details className="text-caption">
        <summary className="w-fit cursor-pointer rounded-control text-action">{t("issueActivityCount", { count: row.activities.length })}</summary>
        <ol className="mt-2 grid gap-2 border-s border-divider ps-4">
          {row.activities.map(activity => <li key={activity.id}>{renderActivity(activity)}</li>)}
        </ol>
      </details>}
      {replyTarget && <div className="border-t border-divider pt-2">
        <NewComment {...context} replyToId={replyTarget} compact inline />
      </div>}
    </>} />;
}
