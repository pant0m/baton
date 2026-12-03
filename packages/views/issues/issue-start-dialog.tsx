import { Button, Dialog, DialogBody, DialogFooter } from "@baton/ui";
import { t } from "../i18n";

export type IssueStartPrompt =
  | { kind: "assignment"; name: string; apply: (statusKey?: "backlog") => void }
  | { kind: "backlog"; description: string; apply: (deferStart?: true) => void; allowDefer: boolean };

export default function IssueStartDialog({ prompt, onClose }: { prompt: IssueStartPrompt; onClose: () => void }) {
  const assigning = prompt.kind === "assignment";
  return <Dialog title={assigning ? t("issueAssignStarts", { name: prompt.name }) : t("issueBacklogStartTitle")}
    onClose={onClose} closeLabel={!assigning && prompt.allowDefer ? t("close") : undefined}>
    <DialogBody>
      <p className="text-muted">{assigning ? t("issueAssignBacklogExplanation") : prompt.description}</p>
    </DialogBody>
    <DialogFooter>
      {(assigning || !prompt.allowDefer) && <Button variant="ghost" onClick={onClose}>{t("cancel")}</Button>}
      {(assigning || prompt.allowDefer) && <Button variant="secondary" onClick={() => {
        onClose();
        if (assigning) prompt.apply("backlog");
        else prompt.apply(true);
      }}>{t(assigning ? "issueAssignWithoutStart" : "issueBacklogDefer")}</Button>}
      <Button onClick={() => { onClose(); prompt.apply(); }}>
        {t(assigning ? "issueAssignAndStart" : "issueBacklogStart")}
      </Button>
    </DialogFooter>
  </Dialog>;
}
