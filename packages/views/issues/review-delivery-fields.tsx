import { commentsQueryOptions, type ReviewDeliveryInput } from "@baton/core";
import { Field, Select, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";

export function ReviewDeliveryFields({ issueId, value, onChange }: {
  issueId: string;
  value: ReviewDeliveryInput;
  onChange: (value: ReviewDeliveryInput) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const comments = useQuery(commentsQueryOptions(api, workspace.id, issueId));
  const choices = comments.data?.comments.filter((comment) => !comment.deleted && !comment.isNote);
  const selected = choices?.find((comment) => comment.id === value.reviewCommentId);
  return <>
    <Field label={t("reviewComment")}>
      {(props) => <Select {...props} value={value.reviewCommentId ?? ""}
        onChange={(event) => onChange(event.target.value ? { reviewCommentId: event.target.value } : {})}>
        <option value="">{t("reviewSummary")}</option>
        {choices?.map((comment) => <option key={comment.id} value={comment.id}>{comment.body.slice(0, 100)}</option>)}
      </Select>}
    </Field>
    {value.reviewCommentId
      ? <p className="whitespace-pre-wrap wrap-anywhere text-caption">{selected?.body}</p>
      : <Field label={t("reviewDelivery")}>
          {(props) => <Textarea {...props} value={value.reviewSummary ?? ""} maxLength={8000}
            onChange={(event) => onChange({ reviewSummary: event.target.value })} />}
        </Field>}
  </>;
}
