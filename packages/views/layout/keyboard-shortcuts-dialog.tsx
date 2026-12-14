import { Button, Dialog, DialogBody, DialogFooter } from "@baton/ui";
import { t } from "../i18n";
import { formatModShortcut, isApplePlatform, modKeyLabel } from "../shared/platform-shortcut";

type ShortcutEntry = {
  id: string;
  label: string;
  keys: readonly string[];
  separator?: "then" | "or" | "plus";
};

function KeyCap({ value }: { value: string }) {
  return (
    <kbd className="inline-flex min-w-6 items-center justify-center rounded border border-divider bg-surface-subtle px-1.5 py-0.5 font-mono text-dense leading-4 font-medium text-ink shadow-[0_1px_0_rgb(24_24_27/0.06)]">
      {value}
    </kbd>
  );
}

function ShortcutKeys({ keys, separator = "plus" }: { keys: readonly string[]; separator?: "then" | "or" | "plus" }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1">
      {keys.map((key, index) => (
        <span key={`${key}-${index}`} className="inline-flex items-center gap-1">
          {index > 0 && (
            <span className="text-[11px] text-muted">
              {separator === "then" ? t("shortcutsThenWord") : separator === "or" ? t("shortcutsOrWord") : "+"}
            </span>
          )}
          <KeyCap value={key} />
        </span>
      ))}
    </span>
  );
}

function ShortcutSection({ title, items }: { title: string; items: readonly ShortcutEntry[] }) {
  return (
    <section className="grid gap-2">
      <h3 className="text-caption font-semibold tracking-wide text-muted">{title}</h3>
      <dl className="divide-y divide-divider/70 rounded-control border border-divider/80 bg-surface-subtle/35">
        {items.map(item => (
          <div key={item.id} className="flex items-center justify-between gap-3 px-3 py-2 text-control">
            <dt className="min-w-0 text-ink">{item.label}</dt>
            <dd className="shrink-0">
              <ShortcutKeys keys={item.keys} separator={item.separator} />
            </dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

export function KeyboardShortcutsDialog({ onClose }: { onClose: () => void }) {
  const apple = isApplePlatform();
  const mod = modKeyLabel(apple);
  const globalShortcuts: readonly ShortcutEntry[] = [
    { id: "palette", label: t("shortcutGlobalSearch"), keys: [formatModShortcut("K", apple)] },
    { id: "quick-chat", label: t("shortcutGlobalQuickChat"), keys: [formatModShortcut("J", apple)] },
    { id: "new-chat", label: t("shortcutGlobalNewChat"), keys: ["Shift", formatModShortcut("J", apple)] },
    { id: "help", label: t("shortcutGlobalHelp"), keys: ["?"] },
  ];

  const navigationShortcuts: readonly ShortcutEntry[] = [
    { id: "go-issues", label: t("issues"), keys: ["G", "I"], separator: "then" },
    { id: "go-inbox", label: t("inboxTitle"), keys: ["G", "N"], separator: "then" },
    { id: "go-my-issues", label: t("myIssues"), keys: ["G", "M"], separator: "then" },
    { id: "go-reviews", label: t("myReviews"), keys: ["G", "R"], separator: "then" },
    { id: "go-projects", label: t("projects"), keys: ["G", "P"], separator: "then" },
    { id: "go-docs", label: t("navDocs"), keys: ["G", "D"], separator: "then" },
    { id: "go-chats", label: t("navChats"), keys: ["G", "C"], separator: "then" },
    { id: "go-workforce", label: t("navWorkforce"), keys: ["G", "A"], separator: "then" },
    { id: "go-dashboard", label: t("navDashboard"), keys: ["G", "O"], separator: "then" },
    { id: "go-settings", label: t("settings"), keys: ["G", "S"], separator: "then" },
  ];

  const triageShortcuts: readonly ShortcutEntry[] = [
    { id: "triage-jk", label: t("shortcutIssueFocusMove"), keys: ["J", "K"], separator: "or" },
    { id: "triage-columns", label: t("shortcutIssueFocusColumn"), keys: ["←", "→"], separator: "or" },
    { id: "triage-open", label: t("commandOpenIssue"), keys: ["Enter"] },
    { id: "triage-peek", label: t("shortcutIssuePeek"), keys: ["Space"] },
    { id: "triage-create", label: t("issueNew"), keys: ["C"] },
    { id: "triage-status", label: t("shortcutIssueStatus"), keys: ["S"] },
    { id: "triage-assignee", label: t("shortcutIssueAssignee"), keys: ["A"] },
    { id: "triage-priority", label: t("shortcutIssuePriority"), keys: ["P"] },
    { id: "triage-labels", label: t("labelEdit"), keys: ["L"] },
    { id: "triage-escape", label: t("shortcutIssueClearFocus"), keys: ["Esc"] },
  ];

  const detailShortcuts: readonly ShortcutEntry[] = [
    { id: "detail-status", label: t("shortcutIssueStatus"), keys: ["S"] },
    { id: "detail-assignee", label: t("shortcutIssueAssignee"), keys: ["A"] },
    { id: "detail-priority", label: t("shortcutIssuePriority"), keys: ["P"] },
    { id: "detail-labels", label: t("labelEdit"), keys: ["L"] },
    { id: "detail-project", label: t("shortcutIssueProject"), keys: ["Shift", "P"] },
    { id: "detail-dates", label: t("shortcutIssueDates"), keys: ["Shift", "D"] },
    { id: "detail-quick-actions", label: t("shortcutIssueQuickActions"), keys: ["Q"] },
    { id: "detail-reply", label: t("shortcutIssueReply"), keys: ["R"] },
    { id: "detail-sidebar", label: t("shortcutIssueToggleSidebar"), keys: [mod, "/"] },
  ];

  return (
    <Dialog title={t("shortcutsDialogTitle")} size="lg" onClose={onClose}>
      <DialogBody>
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="grid content-start gap-4">
            <ShortcutSection title={t("shortcutsGroupGlobal")} items={globalShortcuts} />
            <ShortcutSection title={t("shortcutsGroupNavigation")} items={navigationShortcuts} />
          </div>
          <div className="grid content-start gap-4">
            <ShortcutSection title={t("shortcutsGroupIssueTriage")} items={triageShortcuts} />
            <ShortcutSection title={t("shortcutsGroupIssueDetail")} items={detailShortcuts} />
          </div>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="secondary" onClick={onClose}>{t("close")}</Button>
      </DialogFooter>
    </Dialog>
  );
}
