import { ApiError } from "@baton/core";
import { Button, Callout, Dialog } from "@baton/ui";
import { useRef, useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";

type Current = { body: string; revision: number } |
  { title: string; description: string; revision: number; title_revision?: number; description_revision?: number };

/** The revision to overwrite with: titles and descriptions have their own, older servers only the combined one. */
export function conflictRevision(field: "title" | "description" | "body", current: Current) {
  if (field === "title" && "title" in current) return current.title_revision ?? current.revision;
  if (field === "description" && "title" in current) return current.description_revision ?? current.revision;
  return current.revision;
}
type Conflict = { draft: string; current: Current; text: string; retry: () => void };

export function useRevisionSave(field: "title" | "description" | "body", onDiscard: (current: Current) => void | Promise<void>) {
  const [conflict, setConflict] = useState<Conflict>();
  const [error, setError] = useState<string>();
  const [pending, setPending] = useState(false);
  const writing = useRef(false);

  async function run(action: () => Promise<void>) {
    if (writing.current) return;
    writing.current = true;
    setPending(true);
    setError(undefined);
    try {
      await action();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      writing.current = false;
      setPending(false);
    }
  }

  function submit(draft: string, revision: number, save: (revision: number, overwrite: boolean) => Promise<unknown>, overwrite = false) {
    return run(async () => {
      try {
        await save(revision, overwrite);
        setConflict(undefined);
      } catch (cause) {
        const details = cause instanceof ApiError && cause.status === 409 && cause.code === "stale_revision" ? cause.details : undefined;
        const current = details && "current" in details ? details.current : undefined;
        const text = current && (field === "body" ? ("body" in current ? current.body : undefined) :
          ("title" in current ? current[field] : undefined));
        if (!current || text === undefined) throw cause;
        setConflict({ draft, current, text, retry: () => { void submit(draft, conflictRevision(field, current), save, true); } });
      }
    });
  }

  const dialog = conflict && <Dialog title={t("issueConflict")} busy={pending} onClose={() => setConflict(undefined)}>
    <div className="grid grid-cols-2 gap-3">
      {[[t("issueYourVersion"), conflict.draft], [t("issueCurrentVersion"), conflict.text]].map(([label, text]) =>
        <section key={label} className="min-w-0">
          <h3 className="mb-1 text-caption font-medium text-muted">{label}</h3>
          <p className="max-h-64 overflow-auto whitespace-pre-wrap wrap-anywhere rounded-control border border-divider p-2">{text || "—"}</p>
        </section>)}
    </div>
    {error && <Callout tone="warning" role="alert">{error}</Callout>}
    <div className="mt-4 flex flex-wrap justify-end gap-2">
      <Button variant="ghost" autoFocus disabled={pending} onClick={() => {
        void run(async () => {
          await onDiscard(conflict.current);
          setConflict(undefined);
        });
      }}>{t("issueDiscard")}</Button>
      <Button loading={pending} onClick={conflict.retry}>{t("issueOverwrite")}</Button>
    </div>
  </Dialog>;
  return { submit, pending, error: conflict ? undefined : error, dialog, clearError: () => setError(undefined) };
}
