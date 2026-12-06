import { docQueryOptions, type InboxItem } from "@baton/core";
import { Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";

export default function InboxTriagePanel({ item, target, targetLabel, onOpen, onClose, children }: {
  item: InboxItem;
  target?: string;
  targetLabel: string;
  onOpen: () => void;
  onClose: () => void;
  children: ReactNode;
}) {
  const heading = useId();
  const docId = item.details?.doc_id;
  return <section aria-labelledby={heading} className="grid min-w-0 gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
    <header className="flex flex-wrap items-center justify-between gap-2">
      <h2 id={heading} className="text-caption font-semibold text-muted">{t("inboxPreview")}</h2>
      <Button size="sm" variant="ghost" onClick={onClose}>{t("close")}</Button>
    </header>
    {docId ? <DocumentContext id={docId} /> : (
      <>
        <h3 className="text-heading font-semibold wrap-anywhere">{item.title || t("inboxKindDefault")}</h3>
        {item.body && <p className="text-control text-muted wrap-anywhere">{stripMarkdownPreview(item.body)}</p>}
      </>
    )}
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-divider pt-2">
      {children}
      {target && <NavigationLink variant="inline" className="px-1 text-caption" href={target} onClick={onOpen}>
        {targetLabel}
      </NavigationLink>}
    </div>
  </section>;
}

function DocumentContext({ id }: { id: string }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const query = useQuery(docQueryOptions(api, wsId, id));
  const doc = query.data;
  return <>
    <LoadFeedback queries={[query]} />
    {doc && <>
      <h3 className="text-heading font-semibold wrap-anywhere">{doc.title}</h3>
      {doc.content && <p className="line-clamp-5 text-control text-muted wrap-anywhere">{stripMarkdownPreview(doc.content)}</p>}
    </>}
  </>;
}
