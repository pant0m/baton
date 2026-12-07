# Baton (接力)

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![CI](https://github.com/pant0m/baton/actions/workflows/ci.yml/badge.svg)](https://github.com/pant0m/baton/actions)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](server/go.mod)
[![Node >=22](https://img.shields.io/badge/Node-%3E%3D22-339933?logo=node.js&logoColor=white)](package.json)

English | [简体中文](README.zh-CN.md)

**Baton (接力)** is a workflow-driven human and multi-agent collaboration platform. Humans, local CLI coding agents (`Pi`, `Claude Code`, `Codex`, `Grok`, and `PraisonAI` with local `Ollama` / `vLLM` / `LM Studio`), and coordinated 4-mode agent squads hand off issues across customizable Kanban stages, blocker graphs, human review gates, isolated Git worktrees or Docker container sandboxes, and automated Draft PR + CI fix pipelines — while keeping your model subscriptions, local LLMs, and API credentials strictly on your own machines.

Each new workspace includes a Chief of Staff named 接力官. Tell it what you need in chat. It can answer directly or create a task, assign it to an agent or squad, and tell you where to follow progress. Its agent page shows the built-in role and lets workspace admins add notes for both chats and tasks.

Ask the Chief of Staff to take a piece of work from assignment through acceptance in the same chat. When setup requires a new agent or squad, it previews the role, runtime, full instructions, and steps for an administrator to confirm. If you add a requirement mid-run, the Chief can update the issue and send the change to the assigned agent's live run or queue it for the next one. When a human review is due, the designated reviewer can open the delivery and its files, approve it, or return it with a reason from the chat. The Chief follows the decision and reports the resulting state in that conversation.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/baton-architecture-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/baton-architecture-light.svg">
    <img alt="Baton System Architecture" src=".github/assets/baton-architecture-light.svg" width="100%">
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/baton-workflow-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/baton-workflow-light.svg">
    <img alt="Baton Human and Agent Handoff Pipeline" src=".github/assets/baton-workflow-light.svg" width="100%">
  </picture>
</p>

---

## Key Capabilities

- **Workflow Handoffs, Dependencies & Human Review Gates**
  - Define workspace-wide status libraries and per-project custom workflows where entering a stage automatically hands off the issue to a member, an agent, or a squad with stage-specific instructions.
  - Model DAG blocker dependencies (`Waiting on N`): automatic runs hold until upstream blockers finish, then wake automatically. Hover or focus the badge to see the open prerequisites, how many are done, and whether the assignee starts on its own once they all are.
  - Enforce **Human Review Gates** on critical workflow stages with frozen acceptance criteria, signed delivery comment/summary snapshots, and a dedicated **Awaiting My Review** inbox.
  - Create projects in a compact dialog with an inline icon picker, borderless title and description, property chips (status, priority, workflow, visibility), an expandable panel for lead, dates, and initial repository or local directory, a dialog expand toggle, and `Cmd/Ctrl+Enter` submission.
  - Save personal or workspace-shared filter/layout/column presets as **Saved Views** per issue board or project, and browse built-in and saved views together in a single **All views** table with pin stars (for owned saved views), row actions (rename, share, copy link, duplicate, delete), and a header `+` action.
  - Switch layouts (board, list, table, swimlanes, Gantt) and card properties from the **Display** popover in the compact work toolbar. Board cards show assignee and relative update time by default and hide unset priority. Right-clicking any issue card, list row, or table row (or clicking `⋯`) opens the shared action menu (rename, create subtask, status/priority/assignee/dates, your workspace and private quick actions, open in new tab, pin to sidebar, copy link or titled link, relations, move/reorder, and confirmed delete). Tick rows to edit them in bulk: status, assignee, owner, priority, project, labels (add, remove one, or clear all), start and due dates, and parent, or delete them. Each issue follows the rules of a single edit, and issues that cannot change are listed as skipped. The inbox shows one row per issue with its notification count and status, and read, archive and snooze apply to the whole issue. Opening a row shows the full issue beside the list at the comment that mentioned you, with a floating bar to change status or assignee, run a quick action, snooze or archive; the next row opens afterwards, and `Z` takes back your recent archives and snoozes one at a time, opening each restored row (archiving everything at once cannot be undone). On a wide window the list and the open issue scroll separately. Rows in a wide list reveal triage buttons on hover or keyboard focus, and every row offers a right-click menu alongside the `J`/`K`/`E`/`H`/`U`/`⇧E`/`Enter` shortcuts. An issue you finish or hand to an agent leaves your own inbox; change this under **Settings → Notifications → Auto-archive issues I handled**, where you can also turn off the floating bar on this device.
- **Multi-CLI & Offline Local Model Execution Daemons Across Unlimited Machines**
  - Connect any number of laptops, workstations, or remote dev boxes to a single workspace via outbound HTTP/WebSocket connections (plus HTTP polling fallback — zero inbound firewall ports required).
  - A single `baton daemon` probes and registers `pi`, `claude`, `codex`, `grok`, and `praisonai` (`praisonai-code`) concurrently as distinct runtimes.
  - **Machine names and sharing**: A machine's owner or a workspace owner or admin can rename the machine and choose who may use it from the row menu on the **Runtimes** page. Both apply to every runtime on the machine, and a CLI installed there later joins with the same name and sharing. The name stays when the daemon registers again. Sharing is the whole workspace (the default, also for machines connected earlier), specific members, or the owner only. Workspace owners and admins can always use any machine. Other members see only the machines they may use; binding an agent to another machine, browsing its folders, reading its provider status, and scanning or importing its local skills return `403 runtime_not_shared`. Agents already bound to a machine keep running there when its sharing narrows, and the Chief of Staff is only bound automatically to machines shared with the whole workspace.
  - **Offline & Local LLM Support via `PraisonAI`**: Pair `praisonai-code` with local model servers (`Ollama`, `vLLM`, `LM Studio`) for air-gapped or zero-API-cost agent execution alongside cloud coding CLIs.
  - **Zero server-side model API keys**: Baton never stores or proxies your LLM provider credentials; agents execute using the local CLI logins, local model servers, and environment on each worker machine.
- **Conversational Agent Builder**
  - Describe an agent in a chat, or start from a role preset, and refine it over several messages. Press `Enter` to send and `Shift+Enter` for a new line. Each reply says what changed or asks a focused question.
  - The draft beside the chat stays editable: name, description, model, visibility, instructions, up to three conversation starters, and the skills to bind. The next message revises the draft as you left it and carries the recent conversation. Models come only from the selected runtime's model list.
- **Model lists and failure reasons**
  - Model lists are cached on the server and on the executor (the executor uses a list for 10 minutes, then answers with it while it lists again in the background, and drops it after 6 hours). The refresh button beside the model field lists again on both. Models the CLI names but cannot run on that machine, such as ones that need a newer Claude Code, appear last in the picker with the CLI's reason and cannot be chosen. A typed model ID that is not in the list gets a note, and saving is never blocked.
  - Before a run starts, the executor checks the agent's model and thinking level against the cached list where that list is everything the CLI runs: Claude Code (unless it is pointed at another endpoint or cloud), Grok and Antigravity. A model outside the list fails the run at once with `model_unavailable`, and a thinking level the model does not list with `thinking_level_unsupported`; neither is retried automatically, and the reason names the model, the CLI and the machine. When listing failed, returned nothing, comes from a CLI whose list is not complete, or the run uses a Docker sandbox, the run starts as before. A fallback route can switch to another runtime or model on either failure.
  - Besides authentication, rate limit and quota failures, runs name these failures, none retried automatically: the CLI does not know or cannot use the model (`model_unavailable`), the CLI gave up waiting for the model (`model_unresponsive`; check the model name and the provider, then retry by hand), the conversation no longer fits the model's context window (`context_exhausted`; the next run starts a fresh session), and the provider refused the content (`content_filtered`). Other failures stay temporary and are retried once.
  - The selected runtime drafts the agent with its own CLI on its machine. An unfinished draft is kept in the browser per member and workspace, and reopening the builder offers to resume or discard it. **Create agent** creates the agent, binds the chosen skills, and opens it. **More settings** continues in the full creation wizard with the runtime, model, visibility, starters, and skill choices carried over.
- **Skill & Agent Prompt Version History**
  - Every change to a skill's name, description, `SKILL.md`, or supporting files (create, edit, import from an upload, GitHub, or a runtime, overwrite, GitHub refresh, restore) appends a full snapshot to its history, fingerprinted with the same SHA-256 hash that run claims use for skill bundles. Edits that keep the content, such as toggling default loading, record nothing. A skill created before history existed saves its previous state as a baseline on its first change.
  - An agent's description, instructions, and conversation starters form its prompt. Creating an agent records the first version; later edits record a version only when one of the three changes, so runtime, model, and limit tweaks stay out of the history.
  - **Version history** on a skill page and **Prompt history** on an agent page (and in agent settings → General) list versions newest first with their source and author, show a line diff against the previous version or the current content, and restore an earlier version in one click. A restore appends a new version, so nothing is lost; a skill keeps its current name if another skill has taken the old one. Owners, admins, and admin-triggered Chief of Staff runs can restore, other members can browse, and a private agent's history stays visible only to its creator.
- **IDE Integration via Built-in MCP Server (`baton mcp`)**
  - Expose your Baton workspace (issues, status transitions, review deliveries, comments, agents, squads, and projects) directly to any MCP-compatible IDE or assistant via `baton mcp serve`.
  - One-command setup with `baton mcp connect <cursor|claude-desktop|claude-code|vscode|windsurf>`.
- **3 Local Directory Isolation Modes (`in_place`, `worktree`, `docker_worktree`)**
  - Bind local directories on execution machines in **`in_place`** mode (serial queued execution on the working tree), **`worktree`** mode (concurrent isolated Git worktrees), or **`docker_worktree`** mode (isolated Git worktree mounted inside a sandboxed Docker container so untrusted tests and build scripts stay contained).
  - In `worktree` and `docker_worktree` modes, branches started from the local HEAD replay uncommitted working-tree changes before launch, writable runs queue per issue and deliver to the shared `baton/<issue>` branch, and any leftover dirty files after agent-authored commits are preserved under a hidden Git ref so work is never lost. Parallel reviewers receive a detached read-only snapshot. With an older server that omits the branch model, runs continue to use `baton/<agent>/<issue>`.
  - A sub-issue starts from its parent's local task branch when available and inherits its files. Writable runs integrate finished prerequisites before the agent starts. On squad issues, the leader's run also integrates finished sub-issues. Conflicts appear in the prompt. The issue timeline lists outstanding sources for the next eligible run. A branch started from a parent delivers through the parent's PR.
- **Baton Ship: Secret-Scanned Draft PRs & Automated CI Fix Loop**
  - Enable **`auto_pr` (Baton Ship)** on project resources to automatically scan added `git diff` lines for leaked credentials (`sk-*`, GitHub/GitLab PATs, AWS `AKIA*`, Slack tokens, PEM private keys, Baton `bat_*` tokens — aborting with `ship_secret_detected` without exposing raw values), push the shared task branch, and open or reuse a **GitHub / GitLab Draft PR** linked directly on the run and issue timeline.
  - Report CI outcomes from GitHub Actions, GitLab CI, or scripts via `baton issue ci-report <issue> --status <passed|failed>`: failed checks post structured logs to the issue and automatically enqueue up to **3 `ci_fix` runs** before pausing for human intervention.
- **Issue Done Checks**
  - An issue can carry up to 3 done checks (name, command, timeout 5 to 600 seconds, default 120), edited under "Done checks" in the issue sidebar, with `baton issue create|update --done-check 'NAME[:SECONDS]=COMMAND'` (repeatable; on update it replaces the list, `--clear-done-checks` removes them), or with `done_checks` on the `baton_create_issue` and `baton_update_issue` MCP tools.
  - The executor runs them with the project checks before a run completes, in the run's working directory under the same isolation and environment rules; the run token never enters their environment. A failing done check fails the run with `verification_failed` after at least one repair turn. When the issue's first run starts, the executor runs them once before the agent starts as a baseline; a check that already passed is marked "passed before the work started, so it does not show this work", does not block, and does not count as evidence for the first or later runs while its definition (name and command) is unchanged. The sidebar shows each check's latest result, and the run's verification results mark done checks and baseline results, and on later runs also the done checks that passed before the first run's work (`passed_at_baseline`), so the summary counts the same checks as the evidence header (each check by its latest non-baseline attempt).
  - Members who can edit the issue may set them; guests cannot. A run token cannot change the done checks of the issue its run works on, but may give them to a new issue it creates.
- **Evidence of Done**
  - Every finished issue run carries an evidence level: `checked` (N command checks passed, excluding issue done checks that already passed at their baseline), `self_reported` (no qualifying command check passed), `no_change` (a run in its own worktree left no change, comment or deliverable) or `check_failed`. It appears on timeline run cards (including for guests in their granted projects), the run page, next to a review round's delivery (with a note below the review actions for the two weak levels) and in run comparison. `baton run show <run-id>` and the MCP tool `baton_get_run` return it. The level never changes a run's outcome. Chat runs have none.
  - A plugin hook that declares a `check` without a `command` requires evidence: an agent bound to it fails a code-changing run with `verification_missing` (permanent, not retried) unless a check command (the project's or the issue's, not already passed at baseline) passed, and the run's verification results name the missing checks. Runs that change no code are unaffected. Plugin install and binding previews list the commands that will run apart from instruction text.
  - Within a run, repairing stops when a repair turn fails the checks the same way as the turn before (`verification_repeated`). Timestamps, durations and directories in the output do not count as a difference. The next run on the issue (member retry, re-assignment or CI fix) is told which checks failed, their exit codes and output tail, and the files the failed run changed, and the run page's context receipt displays that carried failure. A CI failure identical to the one that started the last `ci_fix` run starts no new fix (`same_failure=true`). Both stops send the run failure notice to the triggering member and the issue owner, naming the check with its expected and actual result. The single automatic retry of transient failures is unchanged.
  - Workspace owners and admins control **Agents completing issues on their own** (`agent_issue_completion` in **Settings → General**, `PATCH /api/workspace`): `allowed` (default), `checked`, or `reviewed` (always sends the issue to review). Under `checked`, when the active run working on a top-level issue asks to complete it before any finished run has `checked` evidence, Baton keeps the current status, records the requested `done` status on the run (`pending: true` in `completion_review` on `baton issue status` and MCP `baton_move_issue`, telling the agent to finish its run; moving to a non-done status clears the record), and settles the move once the run finishes: if that run ends `completed` with `evidence == "checked"`, Baton completes the issue as the agent (`self_completed`); if it ends `completed` with any other evidence level, Baton redirects it to review (or, if the workflow has no review step to hold it, leaves the status unchanged and notifies run-notification recipients that a member needs to complete it); if the run fails or is cancelled, the pending completion is dropped. Callers that are not the working run on that issue still check the issue's latest finished run's `evidence`. Sub-issues and moves by members are unaffected. When the setting sends an issue to review, Baton picks the first member with access from the issue owner, member creator, member whose action started the run chain, project lead, or workspace owner; if an immediate redirect has no review step to hold it, the move is refused (`409 review_required`) and both `baton issue status` and MCP `baton_move_issue` report the active rule, chosen reviewer, and how to submit delivery. A top-level issue completed by an agent on its own with no member review shows a **Completed by agent** (`self_completed`) badge (sub-issues are not marked) on the issue page, appears in project insights, and can be filtered in issue lists and saved views until a member reviews, completes, or reopens it.
- **4-Mode Agent Squads & Live Mid-Run Steering**
  - Assemble multi-agent **Squads** across four orchestration patterns:
    - **`leader_dispatch`**: Squad lead decomposes work and delegates tasks to members via `@` mentions.
    - **`direct_handoff`**: Peer members hand off directly via `@`, automatically escalating to the squad lead after 3 back-and-forth rounds between a pair or 20 handoffs within 24 hours.
    - **`parallel_review`**: Fans out concurrent `squad_parallel` runs across all non-leader members and automatically triggers a `squad_synthesis` run on the squad lead once every branch finishes.
    - **`maker_checker`**: Pairs a non-leader Maker (`squad_dispatch`) with the Squad Lead Checker (`squad_review`) in an internal verification loop prior to human delivery.
  - The comment composer shows who will receive the comment or is already running. Choose to send without starting for a single comment, or type `/note`. When the comment goes to an agent, typing `/` and part of a skill name offers that agent's enabled skills and inserts `/skill-name` for the agent to use. Workspace members can preview routing with `POST /api/issues/{issue}/comments/preview`, using `body` (an empty string previews the default recipients) and an optional `reply_to_id`.
  - When moving an assigned issue out of Backlog from the status picker, board, or batch toolbar, you can move and start when eligible or move and defer the start. A deferred issue keeps its status and assignee. Start it from the issue page or send a comment that starts work. Assignment and the create form also explain when an assignee will start.
  - A comment that starts a run shows live activity, elapsed time, and stop and transcript controls in its thread. Agent comments from that run reply there by default. Use `baton issue comment add … --top-level` to post separately. The issue header includes an interactive live agent chip (popover with active/queued runs, live duration, full log modal, and stop controls), a task outline jump menu, and a unified `⋯` actions menu (rename, create subtask, open in new tab, pin/unpin, copy link/titled link/ID, delete). The sidebar lists active runs plus the 3 most recent past runs with a toggle for full history, an **Include sub-issues** toggle on parent issues (querying `?include_descendants=true` with issue identifiers), and a lazily loaded **Runs & cost** dialog with cumulative cost/token charts, per-agent totals, and paginated runs.
  - An issue opens with a duplicate banner (including reverse duplicates marked as duplicates of this issue), click-to-edit title, parent lineage with progress, click/double-click-to-edit Markdown description (supporting drag-drop uploads, text-selection annotations, and emoji reactions directly underneath), sub-issues (quiet empty state, collapsible circular progress header, inline status & assignee pickers, hover batch selection, and List/DAG views), and activity. Subscribe or open the subscriber avatar stack from the activity header: workspace owners/admins and the issue's assignee or owner can search and add/remove visible workspace members, while other members see the list read-only and toggle themselves. Comment composers persist unsent drafts locally per user and workspace, support drag-drop and clipboard image paste, expose `#comment-<id>` deep-link auto-expand & highlight, and offer overflow actions (pin/unpin, copy text/link, convert to sub-issue, edit/delete). In descriptions and comments, uploading at the end of a complete Markdown table row puts the attachment in its own paragraph. Uploading inside a cell keeps it inline. Members and the issue's own agent runs can pin up to 3 comments; pinned comments are listed in timeline order under the activity heading and jump to the comment. Editing keeps a pin and deleting a comment removes it. A comment body holds up to 65,536 characters: the composer shows the current length when a comment is over, and the server answers `validation` on field `body` for every web, CLI, MCP and run-token write. Consecutive quiet standalone runs and long trailing activity stretches fold automatically, and the task detail page supports `S`/`A`/`P`/`L`/`Shift+P`/`Shift+D`/`Q`/`R`/`⌘/` (`Ctrl+/`) shortcuts (with `S` listing every status in the task's workflow, marking and focusing the current status, and closing without a request if re-selected) alongside `J`/`K` to move the keyboard cursor in lists and boards, `←`/`→` to move it to the nearest non-empty column on a board or swimlane (keeping the row where it can), and an upgraded side peek drawer (`Space`, with Prev/Next stepping, wrapping property chips, editable description, reactions, sub-issues, and comments). `Shift+D` saves the start and due dates together. Saving an unchanged range simply closes the dialog. Pending delivery has a compact card at the top of activity, highlighted for the assigned reviewer. Completed rounds are available in review history and from their activity entries.
  - With the optional live document service running, everyone edits an issue description in place at the same time: others' cursors show, the issue header shows who is in the description, and typing saves automatically. Mentions (members, projects and docs), dropped or pasted files, and selection annotations work as in edit mode. Web, API, CLI, MCP and agent writes merge into the open session. One person's continuous typing appears as one *description changed* activity; a pause of more than 10 minutes starts a new one. Title and description keep separate revisions (`title_revision`, `description_revision`), so saving one never conflicts with an edit to the other; the combined `revision` keeps its meaning, and `baton issue edit-description --description-revision` / MCP `baton_edit_issue_description.description_revision` check only the description. Without the service the description keeps its edit-and-save flow with the conflict dialog.
  - The desktop right properties sidebar is collapsible (`⌘/` / `Ctrl+/`, persisted per member and workspace; when collapsed, the header shows the "waiting on N" badge of an issue with open blockers, quick Status and Assignee chips, and a **Quick actions** menu, and narrow viewports open properties in a right-hand drawer). Collapsible sidebar sections provide searchable pickers for status, assignee, owner, and set properties, searchable relation lookup (by title or ID), wakeups, run logs (with token/cost totals under **Usage**), and attachments with image thumbnails and copy-link actions, plus quiet creation/update metadata in the footer. Use **Add property** for an unset priority, type, project, labels, or dates, and **Add relation** for parents, dependencies, duplicates, and pull requests. Expand collaboration summons, the handoff swimlane, or versioned deliverables below activity. The browser remembers each section's expansion for the member and workspace.
  - **Workspace issue properties**: owners and admins define up to 20 active typed properties for every issue in **Settings → Issue properties** (text, number, single or multi select, date, checkbox, URL, member or agent, several members or agents), reorder them and archive or restore them; run tokens, including the Chief of Staff's, get `403` on definition changes. Archiving keeps existing values readable and clearable while new values are refused. The issue sidebar edits each active property inline (and shows archived ones that still hold a value), and **Display** in the table layout adds them as columns. `PUT /api/issues/{issue}/properties/{property_id}` with `{"value": …}` (`null` clears) changes one property atomically, so concurrent writers to different properties of an issue never overwrite each other; a rejected option lists the allowed ones.
  - `@`-mention a busy agent in issue comments to **steer mid-run** (`Pi` via live RPC confirmation; `Claude Code` via streaming input with 2-minute echo verification and automatic fallback withdrawal) or queue cleanly for the next run (`Codex` and `Grok` single-turn engines).
  - The comment timeline names each agent that received a live steering attempt and shows a read receipt once the runtime confirms it. Pass an agent name or UUID to `baton comment add --steer` or the MCP `steer_agent_id` field. Baton supplies the mention if needed and reports `steered` or `queued`. Ambiguous name prefixes return the matching visible agents.
- **Private Agent Chats, Global Quick-Chat Drawer (`⌘J` / `Ctrl+J`), & Interactive 3-Step Workspace Setup Guide**
  - Start 1:1 creator-private streaming sessions with any agent. An empty chat shows the agent's description, if it has one. Publish a chat message as a tracked issue and carry its files onto the issue.
  - A new untitled chat starts with a short excerpt of your first message. If an operator enables the assist model, it can replace that excerpt with a title of up to 20 characters in your language. A title you choose takes precedence.
  - Markdown previews in chats, comments, and documents support emphasis next to Chinese, Japanese, and Korean punctuation.
  - Hover over or focus a Markdown table and choose **Expand table** to open it in a dialog with a sticky header and row numbers. Click a column header to sort ascending, descending, or back to the original order, with numbers sorted by value; filter rows by the text of any cell; and use **Copy as TSV** to paste the visible rows into a spreadsheet. Links, inline code, and mentions in cells keep their formatting.
  - Scheduled and condition-based follow-ups appear below the assistant reply that created them. Pass `--summary` or the MCP `summary` field to show a one-line description of up to 160 characters. The chat shows whether a report is pending or has arrived and gives the relative expiry with the exact time on hover. Open the waiting bar for the trigger and scheduling controls.
  - Idle chats with pending wakeups show a waiting preview. When a wakeup fires, an expandable divider shows the trigger reason and the stored message text.
  - Paste, drop, or use the composer’s plus menu to upload files in the full chat or the Quick-Chat Drawer. Send files on their own after upload finishes. Open image previews and download files from the transcript. Stopping a reply before output or editing a queued message restores its attachments to the sender's draft.
  - Text, code, log, config, and CSV/TSV attachments open in a preview from issue attachments, comments, chat messages, and Markdown attachment links. The preview shows the file name and size with **Copy contents** and **Download**. Images in the body of issue comments and document discussions show on their own line as thumbnails up to 192 px tall, and images attached to a comment without appearing in its body show as a row of small thumbnails; the file list under a comment does not repeat them. Selecting a thumbnail opens the image at full size with **Download**, and closing it returns focus to the thumbnail. Text appears with line numbers and markup in a file is shown as source; CSV/TSV files open as a sortable, filterable table with a raw-text view. Files over 64 KB show their beginning with a link to download the whole file; **Copy contents** still copies the whole file, and if the file cannot be loaded the button says it copies only the part shown.
  - Press `Enter` to send in either chat composer, or `Shift+Enter` for a new line. `Cmd+Enter` and `Ctrl+Enter` also send. The composer has one round button: **Send** when it holds text or files, **Stop** when it is empty while a reply runs; hovering or focusing it names the keys. Type or paste a multi-word title after `@` to find its reference. When the mention or skill picker is open, `Enter` selects its highlighted item. Input method composition keeps its normal confirmation keys.
  - While an agent is replying, Baton remembers your last choice to steer the reply or queue the message. If the reply finishes as you steer it, your message stays in the draft and Send starts a new turn. The queue sits above the composer, and a queued message joins the conversation in its turn once it starts. Edit a queued message to restore it to your draft, or delete it. With a reply in progress, you can confirm **Send now** on the first message to end that reply and let the queue advance.
  - A new run receives a bounded excerpt of the description and recent comments for referenced issues the sender can view.
  - While a reply runs, one line below its text shows the runtime's CLI mark, the current phase, and the elapsed seconds; **Full log** appears when you hover over or focus the reply and is always shown on touch screens. The text streams in the form of the finished reply, and the line turns into the reply's duration and time when it ends. Tool steps show compact previews and can be expanded for full inputs and outputs. A finished tool step shows its duration when the engine reports one. Completed replies show their duration and time beside the copy button. Select text in an agent reply and choose **Quote in reply** to add it as a quotation after your draft; nothing is sent. Issue references in a chat show the current status, identifier, and title.
  - The assist model can provide three suggestions for the latest assistant reply and highlights one as the primary suggestion; they sit under a divider labelled **Follow-ups**. Click a suggestion to send it. Resting the pointer on one for about half a second or focusing it opens a card with its full prompt and **Edit** and **Send**; **Edit** (or `Shift`-click) puts the prompt into the composer without sending, after any draft as a new paragraph. Select **换一批** to generate another batch. Without the assist model, the chat shows no suggestions. Queued wakeups show their instruction in the queue.
  - Agents run on executor machines with their own CLI credentials. Server operators can optionally configure the two chat assist features with `BATON_ASSIST_LLM_BASE_URL`, `BATON_ASSIST_LLM_MODEL`, and optional `BATON_ASSIST_LLM_API_KEY`. For a title, the endpoint receives up to 4,000 characters of the first user message. For suggestions, it receives up to 4,000 characters of the latest user message for the turn and up to 8,000 characters of the completed reply. Regenerating also sends the previous labels. User and workspace provider keys stay on executor machines. The server sends no assist requests without a configured base URL and model.
  - The sidebar shows unread chats, and viewing a reply marks it read. Pin, rename, or archive a chat from its list row, or open the agent settings. Active chats show their status in the list and a count on the Quick-Chat launcher. List timestamps show the time today, month and day this year, or the full calendar date for other years. Hover for the complete timestamp.
  - Pin up to 8 active agents you can chat with from the new-chat agent picker or an agent's detail page. Attempting a ninth pin shows the limit in the picker at the current scroll position. A compact bar of pinned agent avatars sits at the top of the Chats sidebar and the Quick-Chat picker: click an avatar to start a new chat immediately, and drag or press `Shift+Left` / `Shift+Right` to reorder. Pins are cleaned up automatically if an agent is archived, made private to another member, or you leave the workspace.
  - Add a wakeup from an issue sidebar or the chat’s **Schedule wakeup** menu, or use `baton wakeup schedule` or `baton_wakeup_schedule` in MCP. In the CLI use `--wait-for review-decided` to wait for an approval, return, or cancellation. Other event rules can wait for a member reply, a field change, a run on an issue to finish, all sub-issues to finish, or a linked PR to merge, close, or finish its checks. Periodic checks support an interval or a daily time. The CLI and MCP require an end time. The chat form prefills an end time 15 minutes before the seven-day limit.
  - Scheduling the same pending condition in a chat updates its instruction and deadline. When the submitting agent sends a revised delivery from a run and moves the issue to the same review status again, Baton opens a fresh round and preserves the prior snapshot in review history.
  - Event wakeups can run once or repeat, with a default cap of 20 and a maximum of 200. They wait 24 hours by default and up to 7 days. At the deadline they can wake the agent or end quietly. One-time schedules can be set up to 30 days ahead. Open a pending chat or issue rule to wake the agent now or edit the instruction. A periodic check that runs at an interval can get a new interval of 1 to 10,080 minutes; it counts from the change, and the next check must come before the end time. Cancelling or removing a rule withdraws the runs it started that are still queued. Failed wakeups can be retried, and archiving a chat cancels its pending wakeups.
  - Summon the non-modal **Quick-Chat Drawer** (`⌘J` on macOS / `Ctrl+J` on Windows & Linux) from any page — sharing live streams and unsent drafts with the full chat view. Attach the current issue or project with a removable reference. In the mention picker, the current page and up to eight recently visited issues and projects appear first. Press `Shift+⌘J` (macOS) or `Shift+Ctrl+J` to start a new chat: elsewhere it opens the drawer on the agent picker (pressing it again while the drawer shows a new chat closes it); on the chat pages it opens the new-chat picker in the chat list without leaving the open chat (on a narrow window, where the list is hidden, it opens the new-chat dialog instead), and Escape returns focus to where it was.
  - On wide windows (where the sidebar stays open) a slim **bottom bar** under the content replaces the floating button. Its left side counts agents at work and, when any, tasks queued for an offline runtime, linking to the running view and the runtimes page. Its right side holds a tab for every chat that is replying (spinner), has an unread reply (dot) or was opened in the drawer; clicking a tab opens that chat in the drawer above it and clicking again collapses it. Closed tabs come back when the chat gets a new reply or is opened again, tabs shrink to share a narrow bar and the ones that still do not fit move into a `+N` menu, **New chat** works like `Shift+⌘J`, and **Chat history** lists recent chats and links to the chat pages. Opened and closed tabs are remembered per workspace on this device only and follow other windows of the same browser without a reload; an empty history says so. After a message is sent the cursor returns to the input, so `Esc` still closes the drawer and hands focus back to the control that opened it, and a queued message whose runtime is offline is marked as such. The chat pages keep only the status side.
  - New workspaces open with an interactive **3-Step Quickstart Card** (1. Connect machine → 2. Create or 1-sentence-generate an agent → 3. Dispatch first issue) alongside an enhanced global `⌘K` / `Ctrl+K` command palette supporting `>` (commands), `#` (issues), and `@` (people/agents/squads) scopes, recent items, members, saved/built-in views, autopilots, workspace switching, localized project statuses, title match highlighting, excerpts when they add text beyond the result title, `⌘↵` / `Ctrl+↵` open-in-new-tab, contextual issue/project drill-down subpages. Choosing a comment opens its issue, expands the resolved thread if needed, and scrolls to the highlighted match. Jumping within the open issue preserves its current URL parameters.
  - **Projects, My Issues & Quick Actions**: Private projects carry a lock mark in the sidebar's expanded project list. Filter projects by lifecycle scope (`All`, `Active`, `Closed`, `Archived`), status, priority, or lead; organize projects into workspace **Folders** with collapsible folder groups (including **No folder**), drag-and-drop, row-menu **Move to folder**, and inline folder switching; switch between table and board layouts with sorting, grouping, toggleable columns (remembered per member and workspace in the browser), inline status/priority/lead edits, overdue markers, and row/context menus (including **Archive project** / **Restore project**). Archiving hides a project from the default list, pauses its active autopilots in the same transaction, and rejects adding or moving issues into it (`409 project_archived`) while keeping existing issues editable; restoring does not resume paused autopilots. Project detail pages keep a persistent collapsible sidebar across **Issues / Overview / Docs / Activity** tabs (synced via `?tab=`) with inline properties, inline icon/title/description editing, a lazily loaded 26-week **Progress Trend & Completion Forecast** chart (`GET /api/projects/{id}/progress`), assignee/label breakdowns, a recent-activity digest, an archived banner with Restore, and a member-only **Subscribe** toggle with subscriber count that delivers project activity to the inbox without duplicating issue notifications. **My Issues** supports `Assigned`, `In Progress`, `Created`, `My Agents`, and `All` scopes (synced via `?scope=`) with search, priority filter, hide-closed, sorting, and group-by-status controls alongside the built-in **Running** and **Subscribed** views. **Quick Actions** support `workspace` (admin-managed, shared) and `private` (creator-only across settings, issue pickers, command palette, CLI, MCP, and Chief of Staff) visibilities, accept issue and document references in prompts, reject uninterpolated `{{…}}` placeholders and direct mentions of members, agents, squads or `@all`, flag archived targets, and can be run directly from issue detail or the command palette (`Q`).
- **Single-Run Hard Guardrails, Cost Governance & Single-File Run Replay Export**
  - Enforce per-agent **Single-Run Hard Budgets** (`max_run_tokens`, `max_run_cost_usd` → `run_budget_exceeded`) and **Doom-Loop Auto-Correction** (`doom_loop_protection`, catching 4 identical consecutive tool calls or 3 `A↔B` cycles, injecting one live corrective steer on steerable engines before aborting with `run_doom_loop`).
  - Track daily, per-model, and per-agent token consumption and CLI-reported USD costs (strictly separating public issue runs from private chats), with configurable 7-day / 30-day workspace soft budgets (80% warning / 100% over-budget indicators).
  - Inspect live **Provider & Subscription Readiness** (`OAuth`, `API Key`, expiration, model count) without transmitting credentials, manage a 4-source **Skill Library** and 3-tier **MCP Server** hierarchy (`Agent Private > Workspace Shared > Local CLI`) with redacted **Run Context Receipts** (including server-delivered built-in skills), and export a run as a standalone **HTML** replay or a **Mermaid** diagram. The HTML uses the active interface language and shows the trigger, agent, tools, and outcome as an offline visual flow. Tool details follow the exporting member’s access.
  - Open **Team → Apps** to connect your personal account to a workspace app. Administrators can add Asana, Linear, Neon, Notion, Sentry, Stripe, Supabase or Vercel from the built-in catalog, or configure another remote MCP service, connect a team account, and grant an app on the agent's detail page. A personal grant uses the account of the member who triggered the run. Your own executors can receive your access token by default. Choose **Also allow shared machines** to allow another member's executor to receive it. If a run needs a connection, your inbox names the task and links to the app. When a token refresh fails, the card asks you to reconnect; after the team account's refresh fails, runs that use the team account leave the app out and each administrator gets one reconnect reminder per app. Once the account is connected, the reminders that asked for it are archived. Authorization returns to the page that started it and shows the result, including when you cancel on the provider's page; if the flow has expired or cannot be recognized, a short page links back to Baton. Changing an app's allowed accounts lists the grants that stop working, and both the agent page and the app card mark them.
  - Use `baton app list` to see installed apps and `baton app grant <app-id> <agent-id> --scope team|personal` to set the account used by an agent. **Settings → MCP Servers** also manages local command-based servers. Both pages use the same workspace configuration. MCP environment values, headers, client secrets and tokens rotate with the workspace data key. When upgrading a deployment with saved credentials or downgrading its storage migration, supply the existing `BATON_JWT_SECRET` to the migration process.
  - **Run log privacy**: set an agent's **Tool call details visibility** to *Creator and admins only* (`tool_details_visibility: restricted`) so other members see each tool call's name, status, and duration but not its inputs and outputs, in run logs, chat tool steps, and replay exports. Workspace owners and admins can **Purge transcript** of a finished run (`POST /api/runs/{id}/purge-transcript`) to delete its event log while keeping status, timing, the context receipt, and token usage and cost.
  - **Server-Delivered Built-In Skills & Content-Addressed Skill Cache**: Daemons advertise protocol capabilities (`skill-bundles-v1`, `platform-skill-v1`) on each run claim. Built-in skills (such as `baton-chief-of-staff`) and Chief of Staff chat instruction sections live on the server, versioned by SHA-256 content hash. Capable daemons receive lightweight skill references on claim, reuse their local content-addressed cache on hit, and fetch missing bundles from `POST /api/daemon/runs/{id}/skills/resolve` (authorized per workspace, runtime, generation, active run, and hash); older daemons without these capabilities keep receiving full inline skill bundles and using their built-in text.
- **Production Team Auth, SSO, Webhooks & One-Command Docker Deployment**
  - Authenticate teams with **SMTP / Resend** verification emails, **GitHub OAuth**, and **Generic OIDC SSO** (Okta, Google Workspace, Keycloak, Entra ID), backed by **revocable server-side device sessions** (`user_sessions`) with instant WebSocket disconnect on revocation. Profile settings identify each signed-in browser and operating system, including headless Chrome and mobile browsers.
  - Connect **Slack**, **Feishu (飞书)**, **Telegram**, and **HMAC-SHA256 Webhooks** for workspace notifications plus signed inbound webhook actions to approve or return **Human Review Gates**.
  - **Create tasks from chat.** Connect a Feishu, WeCom, DingTalk, Telegram, or Slack bot to an agent. Each sender, including the person who connected it, first messages the bot privately and opens a 15-minute binding link. The link page names the platform, agent and chat account before you confirm. Manage your bindings in **Settings → Profile**. Group messages require a mention of this bot; for Feishu, WeCom and Telegram, fill in the bot identifier for group chats or group messages are ignored (the channel card warns while it is empty). For Slack the bot member ID is optional; with it, the bot mention is removed anywhere in a group message. If the agent has not picked up a message after 180 seconds, the bot replies once that the agent is not available right now and the message was saved. Bot replies use your interface language, then the workspace owner's, otherwise Chinese. WeChat uses the account that scanned the QR code.
  - Send `/issue Title` or `/任务 Title`, with an optional description on the following lines. The command word is case-insensitive, accepts a full-width slash, needs no space before a Chinese title and may be addressed as `/issue@botname`; a colon right after the command word is dropped (`/issue: Title`). In a WeCom group the command may follow the bot name directly (`@bot/issue Title`). Slack and Feishu user mentions in the title and description become `@name`, or are removed when the platform sends no name. In a Slack direct message, start with a space if the client intercepts the slash. Open the returned link or your personal inbox item within seven days, edit the task and choose its project and assignee. Creating it in Baton sends its identifier, title and link to the original conversation. The inbox item then shows whether the draft was created, discarded or expired.
  - Deploy the entire production stack (`PostgreSQL 17`, `baton-migrate`, `baton-server` with 6-OS CLI binaries, `Next.js` web, and `Caddy 2` automatic HTTPS) in a single `docker compose -f deploy/docker-compose.prod.yml up -d` command.
- **Multi-OS Releases, Native Desktop Client & Built-in Auto-Update**
  - **Baton Desktop (`apps/desktop`)**: Native Electron client for macOS, Windows, and Linux sharing 100% of `@baton/views` with a local loopback reverse-proxy bridge, dynamic server switcher, System Tray (`Alt+Space` global toggle), **Native OS Notifications** (with click-to-navigate deep links and test notification controls), zero-CLI built-in `baton daemon` supervision (automatic token provisioning via OS-encrypted `safeStorage`), and in-app `electron-updater` Auto-Update under **Settings → Desktop Client** (`设置 → 桌面客户端`).
  - Cross-compiled single-binary CLI & daemon for **6 OS/architecture targets** (`darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`).
  - Dual-source SHA-256 verified `baton update`, **idle-draining `baton daemon` self-update** (finishes active runs before in-place `exec` restart), and one-command `make update` for self-hosted servers.

---

## Plugin pages

Install the **issue-insights** template in **Settings → Plugins** to add an issue overview under **Extensions** and an issue mix tab in each project. Its issue counts include canceled issues, so they can be higher than the count on the project's task tab. Full workspace members see data they can already access. Project tabs automatically scope every source to the open project. Disabling a plugin removes its navigation entries and makes its page URLs unavailable.

To publish a read-only page, put `baton-ui.json` at the root of the plugin bundle. Administrators review each page, its mount, its data sources and any warnings before confirming. Every path that adds or changes pages or the data they read needs that confirmation: template installs, imports, Git installs and syncs, file replacements through `PATCH /api/plugins/<id>` (send `"confirm_pages": true`), and page replacement. To change the pages of an imported or template plugin without losing its data, use **Edit pages** on the installed plugin, which opens with its current `baton-ui.json`, edit, paste or load the new one, preview it and confirm (`POST /api/plugins/preview-ui`, then `PUT /api/plugins/<id>/ui`). Git plugins change their pages by syncing. Invalid JSON is reported with its line and column, and other errors name the field and the reason.

```json
{
  "version": 1,
  "pages": [{
    "id": "open-issues",
    "title": "Issue breakdown",
    "icon": "chart",
    "mount": "project",
    "rows": [[{
      "type": "bar",
      "title": "Issues by status",
      "source": { "kind": "issue_stats", "group_by": "status" }
    }]]
  }]
}
```

Version 1 accepts up to 8 pages in a 64 KiB file. Page IDs start with a lowercase letter and accept lowercase letters, digits, underscores and hyphens up to 64 characters. Page titles, block titles, link labels, column labels and text block `markdown` are either a string or an object with `zh-CN` and/or `en` text, such as `{"zh-CN": "任务概览", "en": "Issue overview"}`. Baton shows the viewer's UI language, then English, then Chinese. A page has a title of up to 80 characters, a `workspace` or `project` mount, an optional `chart`, `table` or `file` icon, and 1–12 rows of 1–3 blocks. Workspace pages open at `/<workspace>/x/<plugin-id>/<page-id>`.

| Block | Source or content |
| --- | --- |
| `number` | `issue_stats` for a total, `usage` for a metric, or `plugin_data` containing `{"value":7}` |
| `table` | `issues` for a filtered issue list, or `plugin_data` containing an array of row objects. A `plugin_data` table may declare `columns`, such as `[{"key":"name","label":{"en":"Name"}},{"key":"score"}]`, which set the columns, their labels and their order. Without it, the columns follow the key order of the first row as written. |
| `bar` | `issue_stats` with `group_by`, or `plugin_data` containing rows such as `{"label":"Open","value":7}` |
| `trend` | `usage` by day, or `plugin_data` containing rows such as `{"date":"2026-01-01","value":7}` |
| `text` | `markdown` up to 4,000 characters, with an optional title |
| `link` | A title and an `href` up to 2,048 characters. A path such as `/issues` opens in the workspace. HTTP(S) addresses open in a new tab. |

Data blocks require a `title` and a `source`. A block whose `type` this Baton does not know is kept if it is an object with a lowercase `type`; the preview lists it as not supported by this version and the page shows the block's title, when it has one, above a "needs a newer Baton" placeholder. Such a block may not contain `javascript:` or `data:` links anywhere and may nest at most 8 levels; the Baton version that knows the type validates the rest when the plugin is next installed or its pages next change. The preview also warns about custom properties or statuses the workspace does not have yet. Issue tables sort priority and status by their defined order. Both issue sources accept saved-view `filters`, including a `property_values` object keyed by custom-property UUID. Statistics group by `status`, `type`, `label`, `assignee` or `property:<uuid>`. Usage accepts `range` (`7d`, `30d` by default, or `90d`) and `metric` (`run_count` by default, `total_tokens`, `cost_usd` or `duration_ms`). The complete built-in manifest shows both mounts. [issue-insights example](server/internal/service/templates/issue-insights/baton-ui.json)

A `plugin_data` source names a `key`. A run of an agent bound to the enabled plugin can write through `baton plugin data put <plugin-id> score --value '{"value":7}'` or the `baton_plugin_data_put` MCP tool. A workspace owner or administrator can also send `PUT /api/plugins/<plugin-id>/data/score` with a personal access token and `{"value":{"value":7}}`. Add `--project <id>` or a `project_id` field in the request body to write a value for that project; a `project_id` query parameter on `PUT` is rejected. Keys are scoped to the plugin and project. Full members can read workspace keys and keys for projects they can see; a key that was never written reads as `{"value": null}`. Objects with a repeated key, at any depth, are rejected. Delete a key with `baton plugin data delete <plugin-id> score`, the `baton_plugin_data_delete` MCP tool or `DELETE /api/plugins/<plugin-id>/data/score`, under the same rules as writing; a project key is named with `?project_id=<id>`, and a request body is rejected. The delete answers 204 with an `X-Baton-Removed` header holding the number of rows removed (0 for a key that was never written), and the command and tool report `deleted` accordingly. Each plugin can store 128 keys and 1 MiB in total, with a 64 KiB limit per value. Uninstalling the plugin deletes its pages and its values.

## Quick Start

### Prerequisites

- **Docker** & **Docker Compose** (for PostgreSQL 17)
- **Go 1.27+**
- **Node.js 22+** & **pnpm 10+**

### Launch Locally

```sh
pnpm install
cp .env.example .env
openssl rand -hex 32
```

Paste the generated hex secret into `BATON_JWT_SECRET` inside `.env`, then start PostgreSQL, migrations, the Go server, and the web app:

```sh
make up
```

Open the `Web` URL printed in the terminal (default: `http://127.0.0.1:3000`), enter any valid email address, sign in with the local dev verification code **`888888`**, and create your workspace.

```sh
make status   # Check local PostgreSQL, API server, and web process status
make down     # Stop processes started by this local environment
```

**Custom Ports & Reverse Proxies**:
- If port `8080` (API) or `3000` (Web) is in use, set `BATON_PORT` and `BATON_WEB_PORT` in `.env`, and update `BATON_APP_URL` accordingly (e.g., `http://127.0.0.1:3001`). Always open the exact hostname configured in `BATON_APP_URL` so auth cookies match.
- If a reverse proxy does not forward WebSocket upgrades on `/api/realtime`, set `NEXT_PUBLIC_BATON_REALTIME_URL` (same hostname) at web build time and list extra origins in `BATON_ALLOWED_ORIGINS`.

> [!IMPORTANT]
> **Development Verification Code Note**: Setting `BATON_DEV_VERIFICATION_CODE=888888` in `.env` is strictly for local development (`BATON_ENV=development`) and enforces loopback hostnames (`127.0.0.1` / `localhost`) for `BATON_HOST` and `BATON_APP_URL`. For shared LAN or public-internet team deployments, use the production Docker stack below (`BATON_ENV=production`) with SMTP/Resend email delivery or GitHub/OIDC SSO and revocable server-side sessions.

### Production Deployment (One-Command Docker Stack)

Deploy PostgreSQL 17, automatic schema migrations (`baton-migrate`), the Go API server (preloaded with 6-platform `baton` CLI binaries for `/api/cli/install.sh` & `/api/cli/install.ps1`), the Next.js web app, and Caddy 2 (automatic HTTPS in production or HTTP on LAN) in one command:

```sh
cp deploy/.env.prod.example deploy/.env.prod
# Edit deploy/.env.prod:
#   - Set POSTGRES_PASSWORD (and matching password in BATON_DATABASE_URL)
#   - Set BATON_JWT_SECRET (generate via: openssl rand -hex 32)
#   - Set BATON_DOMAIN (e.g. baton.example.com for auto-HTTPS, or :80 for LAN HTTP)
#   - Set BATON_APP_URL (e.g. https://baton.example.com or http://192.168.1.50)
#   - Optionally configure SMTP / Resend email and GitHub OAuth / OIDC SSO

docker compose -f deploy/docker-compose.prod.yml up -d
```

Caddy routes `/api/*` (including `/api/realtime` and `/api/daemon/ws` WebSockets) and `/health` directly to `server:8080`, and all UI traffic to `web:3000`. Persistent volumes (`baton_pgdata`, `baton_uploads`, `baton_caddy_data`) preserve your database, uploaded attachments, and TLS certificates across upgrades.

---

### Interface language

Baton supports Simplified Chinese and English in the web and desktop apps. On first use, Baton chooses English when your preferred browser or system language starts with `en`, and Simplified Chinese otherwise. Change it from the account menu at the bottom of the sidebar (**Interface language**) or in **Settings → Profile → Interface language**. The choice is saved to your account and applies immediately. The same menu holds your profile, the theme (light, dark or follow system), the keyboard shortcuts and **Sign out**.

### Deleting your account

Members can delete their own account in **Settings → Profile → Delete account**, only from a signed-in web or desktop session; personal access tokens and run tokens are refused. If you are the only owner of a workspace that has other members, make another member an owner or remove them first. The confirmation lists the workspaces deleted with your account (you are their only member) and the workspaces you leave. After you type your account email and enter the code emailed for this purpose (separate from sign-in codes, valid for 10 minutes, 5 attempts, resend after 60 seconds), the issues, comments, and documents you wrote stay, every session, access token, and SSO link is deleted, and the email address can sign up again. If the workspaces to delete change before you confirm, the server refuses and asks you to review them again.

### Member timezone

Members can save an IANA timezone (for example `Asia/Shanghai`) in **Settings → Profile → Timezone** or via `baton me --timezone <iana>` (`--clear-timezone` to unset). When unset, the settings field prefills from the browser without auto-saving. Member-initiated runs (chats, issue runs, and member-owned wakeups) include the saved timezone in the run context, Chief of Staff daily digest starters prefer it over browser detection, and daily periodic wakeups created by member-originated Chief of Staff runs default to it when no explicit `time_zone` is supplied.

### Workspace guests

Owners and admins can invite **guests** from **Settings → Members and invites**: pick the **Guest** role and check the projects the guest may open (1 to 100). A guest sees and works on the issues, docs, comments, search results and inbox items of those projects only, whatever each project's visibility, and never sees work outside projects. Guests read project details without changing them, and do not delete issues or documents, edit issues in bulk, organize doc folders, move documents, set dependencies or duplicates, pin comments, or add deliverables. Their sidebar and command palette leave out chats, the workforce, autopilots, usage, dashboards, saved views and workspace settings. A guest cannot assign or hand work to agents or squads (`403 guest_agent_forbidden`), mention agents, squads or everyone (`403 guest_mention_forbidden`), or start runs; their comments reach people only. Run lists show a guest the status and timing of agent runs without runtime, branch, model or failure details, and run logs are closed to them. Owners and admins change a guest's projects with **Edit projects** in the member list (`GET`/`PUT /api/members/{user_id}/projects`) and can promote a guest to member. A member cannot be turned into a guest.

### Delete a workspace

Workspace owners can open **Settings → General → Delete workspace** and type the workspace slug to confirm permanent deletion. Members and agents lose access immediately, connected daemons stop active runs, and the slug is available for reuse. The server clears workspace data and uploaded files in the background. After confirmation, Baton opens another joined workspace, or onboarding if there are none.

When rolling back migration 079, allow the running server to finish purging any deleted workspaces first.

## Installing `baton` CLI & Connecting Execution Machines

### 1. Install `baton`

Once your server has built distribution binaries (`make cli-dist`, or `make cli` for your host OS), any worker machine can install the matching binary directly from your Baton server or from [GitHub Releases](https://github.com/pant0m/baton/releases):

- **macOS & Linux (POSIX Shell)**:
  ```sh
  curl -fsSL <SERVER_URL>/api/cli/install.sh | sh
  ```
- **Windows (PowerShell)**:
  ```powershell
  irm <SERVER_URL>/api/cli/install.ps1 | iex
  ```

#### Supported Release Targets

| Operating System | Target (`GOOS/GOARCH`) | Release Archive |
| --- | --- | --- |
| macOS (Apple Silicon) | `darwin/arm64` | `baton_<version>_darwin_arm64.tar.gz` |
| macOS (Intel) | `darwin/amd64` | `baton_<version>_darwin_amd64.tar.gz` |
| Linux (x64) | `linux/amd64` | `baton_<version>_linux_amd64.tar.gz` |
| Linux (ARM64) | `linux/arm64` | `baton_<version>_linux_arm64.tar.gz` |
| Windows (x64) | `windows/amd64` | `baton_<version>_windows_amd64.zip` |
| Windows (ARM64) | `windows/arm64` | `baton_<version>_windows_arm64.zip` |

### 2. Connect an Execution Machine

Install and authenticate at least one supported coding CLI (`pi`, `claude`, `codex`, `grok`, or `praisonai-code` backed by local `Ollama` / `vLLM` / `LM Studio`) on the machine, then run `baton setup`:

```sh
# Same machine (interactive browser auth + workspace selection + background daemon)
baton setup --workspace <workspace-slug>

# Remote worker machine (headless API token auth)
baton setup --server-url <SERVER_URL> --token --workspace <workspace-slug>
```

With a personal access token in `BATON_TOKEN`, run a workspace command without creating a local profile. For example, `baton --server <SERVER_URL> --workspace <workspace-slug-or-uuid> status list`. A slug is resolved through your profile. A UUID selects the workspace directly.

#### Offline & Local Model Execution (`PraisonAI` + `Ollama` / `vLLM` / `LM Studio`)

Baton natively supports **`PraisonAI`** (`praisonai-code`) so agents and squads can run against local open-weight models without cloud API dependencies:

```sh
# Example: local Ollama runtime with praisonai-code
ollama pull qwen2.5-coder:32b
pip install praisonai-code

# Start baton daemon (automatically discovers praisonai-code alongside cloud CLIs)
baton daemon start -d --clis praisonai
```

You can point agents at any local `Ollama`, `vLLM`, or `LM Studio` OpenAI-compatible endpoint via agent environment variables or your local `praisonai-code` configuration — all model traffic stays strictly on the worker machine.

### 3. Manage `baton daemon` & System Autostart

```sh
baton daemon start -d --machine-name "dev-macbook" --browse-root "$HOME/projects" --max-concurrency 6
baton daemon status
baton daemon logs -f
baton daemon stop

# Configure login/boot autostart (LaunchAgent on macOS, user systemd unit on Linux)
baton daemon autostart enable
baton daemon autostart status
baton daemon autostart disable
```

When a Codex warm turn fails, `baton daemon logs` shows the turn error and the redacted tail of stderr, including diagnostics written during shutdown. Codex quota exhaustion is a permanent failure.

Key flags for `baton daemon start`:
- `-d`, `--background`: Run detached in the background.
- `--machine-name`: Display name in the **Runtimes** UI (defaults to OS hostname). A name set on the **Runtimes** page or with `baton runtime rename` takes precedence.
- `--browse-root`: Root directory allowed for web folder browsing and local project resource binding.
- `--max-concurrency`: Concurrent runs for each agent CLI on this machine (`1`–`16`, default `6`). The daemon registers one runtime per CLI and gives each this limit, so five CLIs at `2` can run ten at once. An agent runs at most the smaller of this value and its own concurrency limit.
- `--clis`: Comma-separated subset of `pi,claude,codex,grok,praisonai` (probes all installed engines by default).
- `--pi-binary`, `--claude-binary`, `--codex-binary`, `--grok-binary`, `--praisonai-binary`: Explicit CLI binary paths (or `BATON_<ENGINE>_BINARY`).
- `--auto-update`: Override background self-update (`true`/`false`, or `BATON_AUTO_UPDATE=0`).

### 4. Connect Your IDE via MCP (`baton mcp`)

Run `baton` as a stdio Model Context Protocol (MCP) server so interactive IDE coding assistants can list issues, read acceptance criteria, post comments, submit review deliveries, and inspect agents or squads directly:

```sh
# One-command automatic MCP registration for supported IDEs & assistants
baton mcp connect cursor
baton mcp connect claude-desktop
baton mcp connect claude-code
baton mcp connect vscode
baton mcp connect windsurf

# Or launch the stdio MCP server directly in custom MCP client configs
baton mcp serve
```

Use `baton_issue_dependencies` to list prerequisites, `baton_add_issue_dependency` to add one, and `baton_remove_issue_dependency` to remove one. To set prerequisites at creation, pass `depends_on` to `baton_create_issue`.

`baton mcp serve` scopes `tools/list` by caller role: personal logins and Chief of Staff runs receive the full catalog, ordinary issue runs receive only the issue, document, wakeup, and workspace read tools accepted for an issue run token (plus `baton_wakeup_checkin` on wakeup runs and `baton_assign_issue` on squad leader runs), and non-Chief chat runs receive read-only and document tools (plus `baton_create_issue` when issue creation is delegated). Calling a withheld `baton_*` tool returns a role error explaining what to use instead.

---

## Auto-Update

### CLI Self-Update (`baton update`)

`baton update` fetches newer releases from either your connected Baton server (`/api/cli/version` + `/api/cli/binary`) or [GitHub Releases (`pant0m/baton`)](https://github.com/pant0m/baton/releases), verifies the SHA-256 checksum, and atomically swaps the executable (automatically renaming the active binary to `.old` on Windows):

```sh
baton update                           # Auto source: connected Baton server first, GitHub Releases fallback
baton update --check                   # Check for updates without modifying the binary
baton update --source server           # Update strictly to the connected Baton server's hosted version
baton update --source github           # Update from GitHub Releases (pant0m/baton)
baton update --force --restart-daemon  # Reinstall and trigger a background daemon restart
```

### Idle-Draining Daemon Auto-Update

`baton daemon` enables background update checks by default (`auto_update = true`):

```sh
baton config set auto_update true      # Enable persistent daemon auto-update (default)
baton config set auto_update false     # Disable persistent daemon auto-update
```

**Zero-interruption guarantee**: When `baton daemon` detects and verifies a newer binary, it stages the update on disk and immediately **stops claiming new runs** while keeping heartbeats and event streams alive for all in-flight agent runs. Only after active runs naturally drain to zero does the daemon restart — using an in-place `exec` syscall on Unix (preserving the same PID) or spawning the updated background process on Windows.

### Self-Hosted Server Upgrade (`make update`)

Upgrade a self-hosted Baton checkout in one command:

```sh
node scripts/self-update.mjs --check   # Check remote repository for available updates
make update                            # Pull latest commits, run DB migrations, rebuild CLI/web, and restart
```

#### Upgrade notes

- **Required evidence for plugin checks without a command.** Agents bound to the built-in **TDD verification gate** plugin, or to any plugin hook that declares a `check` without a `command`, now fail runs that change code with `verification_missing` unless a project verification command passes. Before upgrading, add verification commands to the project's repository or local directory resource, or unbind the plugin from agents whose projects have none.
- **Agents completing issues on their own defaults to `allowed`.** Nothing changes on upgrade until a workspace owner or administrator updates **Settings → General → Agents completing issues on their own** to **Needs a machine check** (`checked`) or **Needs member review** (`reviewed`).

### Desktop Client (`apps/desktop`) & In-App Auto-Update

Baton Desktop bundles the full workspace UI alongside a supervised sidecar `baton` daemon so you can connect a laptop or workstation without running terminal setup commands:

- **Zero-CLI Built-in Daemon**: Signing into a workspace automatically provisions a scoped desktop access token (encrypted via Electron `safeStorage`), enriches the login-shell `PATH` (`pi`, `claude`, `codex`, `grok`, `git`, `node`), and supervises `baton daemon` in the background.
- **Dynamic Server Switcher & Loopback Bridge**: Connect to a local (`http://127.0.0.1:8080`) or remote HTTPS Baton server and switch servers live from **Settings → Desktop Client** (`设置 → 桌面客户端`).
- **System Tray & Global Shortcut**: Minimizes to the System Tray while the built-in daemon is enabled and toggles window focus with `Alt+Space`.
- **Quit Protection for Active Runs**: Quitting while the built-in daemon is executing agent runs first shows how many runs are in progress. **Cancel** keeps Baton and the daemon running; **Stop runs and quit** stops the daemon, interrupting those runs, and exits. Restarting to install an update quits without asking.
- **Native System Notifications**: Fires OS-level notifications when issue or chat runs finish (`completed` / `failed`) or when an issue enters a **Human Review Gate**; clicking a notification focuses Baton Desktop and navigates directly to the target issue or chat. Manage the **Enable Native System Notifications** switch and **Send Test Notification** (`发送测试通知`) button in **Settings → Desktop Client** (`设置 → 桌面客户端`). In **Settings → Notifications**, chat replies (finished or failed) have their own **Chat replies** switch, while the run completed and run failed switches cover issue runs. Chat replies do not go to the inbox, and no alert appears while you are viewing that chat.
- **Desktop Auto-Update (`electron-updater`)**: Checks GitHub Releases (`pant0m/baton`) on startup and every 60 minutes when enabled, with one-click check, download progress, and restart-to-install inside **Settings → Desktop Client** (`设置 → 桌面客户端`).

> **macOS Gatekeeper Note (Unsigned Community Builds)**
> Community release `.dmg` builds are ad-hoc signed without an Apple Developer ID notarization ticket, so downloading via Safari/Chrome triggers macOS Gatekeeper (*"Apple could not verify 'Baton' is free of malware"*). You can either:
> 1. Install directly via terminal (bypasses browser quarantine automatically):
>    ```sh
>    curl -fsSL https://raw.githubusercontent.com/pant0m/baton/main/scripts/install-desktop-macos.sh | bash
>    ```
> 2. Or clear the quarantine attribute on an already-installed `/Applications/Baton.app`:
>    ```sh
>    xattr -cr /Applications/Baton.app
>    ```
>    (Alternatively, open **System Settings → Privacy & Security** and click **Open Anyway**.)

```sh
make desktop-build  # Build the Vite renderer SPA and Electron main/preload bundle
make desktop-dist   # Build 6-OS CLI sidecars and package native Electron installers (.dmg / .exe / .AppImage)
```

---

## CLI Reference & Exit-Code Contract

```sh
# Auth & workspace configuration
baton login                            # Browser OAuth-style local redirect login
baton login --token                    # Read API token from BATON_TOKEN or stdin
baton whoami
baton me [--timezone <iana> | --clear-timezone]
baton workspace list
baton workspace get --output json      # Current workspace metadata and caller/originator role
baton workspace use <workspace-slug>
baton member list
baton search "release" --category issue
baton config get server_url

# Issues, reviews & comments
baton issue list --status todo --status in_progress --assignee me --limit 50
baton issue get BAT-12 --output json
baton issue children BAT-12
baton issue pull-requests BAT-12
baton issue batch update BAT-12 BAT-13 --status in_progress --priority high
baton issue create --title "Audit release pipeline" --description-file ./desc.md --depends-on BAT-10 --depends-on BAT-11
baton issue update BAT-12 --description-file ./updated-desc.md --revision 2
baton issue dependency list BAT-12
baton issue dependency add BAT-12 BAT-11
baton issue dependency remove BAT-12 BAT-11
baton issue status BAT-12 in_progress
baton issue status BAT-12 in_review --review-summary "All checks green"
baton issue assign BAT-12 agent:<agent-uuid>
baton issue comment add BAT-12 --body "Starting investigation"
baton issue comment add BAT-12 --body '![Result](./out/chart.png)' --attachment ./out/chart.png
baton attachment upload ./out/report.html
baton comment add BAT-12 --steer '<agent-uuid>' --body 'Also check the changelog. [@Reviewer](mention://agent/<agent-uuid>)'
baton issue comment list BAT-12
baton comment pin BAT-12 <comment-uuid>
baton issue react BAT-12 👍
baton issue subscribers list BAT-12
baton issue subscribers add BAT-12 <user-uuid>
baton issue runs BAT-12 --include-descendants
baton issue property list BAT-12
baton issue property set BAT-12 Severity High
baton issue property set BAT-12 Reviewers member:<user-uuid> agent:<agent-uuid>
baton issue property set BAT-12 Severity --clear
baton issue ci-report BAT-12 --status failed --check "ci/test" --summary "2 unit tests failed" --pr-url https://github.com/org/repo/pull/42

# Agents, squads, runtimes, projects, inbox, wakeups, autopilots, skills & IDE MCP
baton agent list
baton agent copy <source-agent-id> --name "Reviewer Copy"
baton project activities <project-id>
baton project archive <project-id>
baton project restore <project-id>
baton project subscribe <project-id>
baton project unsubscribe <project-id>
baton project resource update <project-id> <resource-id> --label "Main Repo"
baton project workflow preview <project-id> --workflow <workflow-id>
baton inbox list --unread
baton inbox snooze <item-id> --until 3h
baton wakeup update <wakeup-id> --delay-minutes 30
baton autopilot cron-preview --expr "0 9 * * *" --timezone Asia/Shanghai
baton autopilot create --name "Daily Digest" --execution-mode run_only --trigger-kind schedule --cron "0 9 * * *" --timezone Asia/Shanghai --assignee agent:<agent-uuid> --description-template "Summarize open blockers for {{date}}"
baton squad list
baton squad get <squad-uuid>
baton runtime list
baton runtime models '<runtime-uuid>'
baton runtime rename '<runtime-uuid>' "Build box"
baton runtime share '<runtime-uuid>' --mode members --member '<user-uuid>'
baton status list
baton project list
baton skill list
baton skill import ./my-skill --on-conflict=rename
baton mcp serve
baton mcp connect <cursor|claude-desktop|claude-code|vscode|windsurf>
```

The dependency commands and the repeatable `--depends-on` flag accept issue identifiers or UUIDs. An assigned issue starts automatically once all its prerequisites are done. A canceled prerequisite keeps it waiting. The Chief of Staff can set prerequisites on any issue in the workspace. Squad leaders can set them only on their current issue and its direct sub-issues.

From the repository root, run `baton skill import ./skills/brainstorming` to add the Chinese brainstorming skill to the selected workspace. You can also upload the file in the skill library. To make it available across an agent’s runs, enable it in the agent’s Skills settings. For an explicit request, type `/` in the chat composer, choose `/brainstorming`, then send your message. The selection applies to that message. If a reply is in progress, the message goes into the queue so the skill can load on its own turn. [SKILL.md](skills/brainstorming/SKILL.md)

During automated runs, `baton daemon` injects a single-run `BATON_RUN_TOKEN`, `BATON_API_URL`, and `BATON_WORKSPACE_ID` exclusively into the agent subprocess environment (never into prompts, logs, or files). The server derives actor authorship strictly from the run token and revokes it as soon as the run finishes or is canceled. Each run records the member who started its chain (`origin_user_id`) and scopes visibility across projects, issues, documents, search, runs, private or member-shared agents, peer asks, and review candidates to that origin member's current workspace access, while keeping the run's own bound issue and project reachable for the life of the run. What a run may do in a member's name (administer the workspace, manage subscribers, create things for a member) still depends on the member who triggered that run directly. A run that leads to a run of an agent shared with named members is recorded as triggered by the agent that led to it; whether it may use that agent follows the origin member, and it stops when that member loses access or leaves the workspace. Run comparison, squad and sub-issue graphs, agent workload and health, usage analytics, runtime metrics, autopilot run history, and deliverable downloads likewise include only issues the caller can see.

`baton comment add`, `baton issue create`, and `baton issue update` take repeatable `--attachment` values: an attachment UUID or a local file. The CLI uploads each file and points the inline Markdown links and images that name it at `/api/attachments/<id>`, adding `?download=1` to links to files that are not images. Code spans, code blocks, and reference-style links keep their text. A comment attaches the files, and an issue adds them to its description attachments. For `baton issue create`, a UUID still carries a chat attachment. `baton attachment upload <file>` uploads one file and prints its ID and URL, or the API response with `--json`.

With `BATON_RUN_TOKEN`, those commands and `baton doc create`, `update`, and `edit` exit with code 2 when a Markdown link or image points at the runtime's own files: a `file:` URL, a drive or `~/` path, an absolute path under a local directory such as `/Users/`, `/home/`, or `/tmp/` or inside the working directory, or the path of a file that exists. The error names each target and how to upload it. Links the edited text already had are not checked. Personal tokens are not checked.

`POST /api/issues` takes `description_attachment_ids` as well: unbound files the creator uploaded become the new issue's description attachments in the same request. A run uploads as its own agent. Issue runs, Chief of Staff runs, delegated issue-creation runs, and document-discussion runs may call `POST /api/attachments`; other chat runs get `403`. A run attaches only unbound files its agent uploaded: to its own comments, to descriptions of issues it may edit, and to issues it creates. Another uploader's file returns `400`. A run can add description attachments but not remove them (`403`), and `DELETE /api/attachments/{id}` stays member-only. A run can download its agent's unbound uploads, which are deleted after a day like members' unbound uploads.

The matching MCP tools are `baton_update_issue`, `baton_add_comment`, `baton_react_issue`, `baton_issue_property_list` (with an optional `issue` to include its values), `baton_issue_property_set` (typed `value`, or `clear`), `baton_manage_issue_subscriber`, `baton_list_issue_runs` (with optional `include_descendants`), `baton_get_issue_usage`, `baton_create_agent`, `baton_list_runtimes`, `baton_list_runtime_models`, and `baton_autopilot_*` (with `execution_mode`: `create_issue` or `run_only`). A Chief of Staff run may change issue titles and descriptions across its workspace. Other issue runs may change the title and description of their own issue. Agent creation, autopilot management, and model discovery use the existing workspace administrator permission, including Chief of Staff runs initiated by an administrator.

### Stable Exit-Code Taxonomy (`server/internal/cli/exit.go`)

Scripts and coding agents can branch reliably on `baton` exit codes:

| Exit Code | Category | Meaning |
| --- | --- | --- |
| `0` | `ExitOK` | Command succeeded. |
| `1` | `ExitGeneral` | Network/I/O failure, conflict (`409`), rate limit, server error (`5xx`), or signal cancellation. |
| `2` | `ExitUsage` | Unknown command/flag, bad argument count, invalid flag/config value, no workspace selected, or HTTP `400` (`"validation"`). |
| `3` | `ExitAuth` | Not logged in, malformed/rejected token, personal login required, or HTTP `401` / `403`. |
| `4` | `ExitNotFound` | HTTP `404` (`"not_found"`) or unknown workspace slug. |

An argument that names a resource only by UUID (a project, agent, squad, skill, document, run, view, workflow, label, autopilot, inbox item or runtime) is checked before any request, and anything else exits with `2` and says the argument must be a UUID. Issue arguments also take an identifier such as `ENG-12` and are sent to the server as given.

---

## Architecture & Verification

### Monorepo Layout

| Path | Responsibility |
| --- | --- |
| `server/` | Go 1.27 backend (`cmd/server`, `cmd/baton`, `cmd/migrate`), Chi handlers, lock-ordered services, `sqlc` PostgreSQL queries, dual WebSockets, `pkg/protocol`, `baton mcp` IDE bridge, and `pkg/agent` CLI adapters (`pi`, `claude`, `codex`, `grok`, `praisonai`). |
| `packages/core/` | Headless TypeScript SDK (`@baton/core`): Zod-validated API client, TanStack Query keys & invalidation recipes, Zustand UI stores, and canonical `RunEvent` stream reconstruction. |
| `packages/ui/` | Reusable UI primitives and styling (`@baton/ui`), zero business or API coupling. |
| `packages/views/` | Domain feature modules (`@baton/views`), `shared → platform → i18n` boundaries, and unified `t()` localization catalog. |
| `apps/web/` | Next.js 16 App Router shell, layouts, and `/api/*` routing. |
| `apps/desktop/` | Electron desktop client (`@baton/desktop`): Vite SPA shell, loopback API/WebSocket proxy bridge, zero-CLI `baton daemon` supervisor, System Tray, and `electron-updater` packaging. |
| `deploy/` | One-command production deployment stack (`docker-compose.prod.yml`, `Caddyfile`, `.env.prod.example`) paired with the multi-stage root `Dockerfile`. |
| `e2e/` | Playwright end-to-end test suites using deterministic fake CLIs against an isolated `baton_e2e` database. |
| `scripts/` | Architectural import-cycle tests, ESLint boundary rules, fake CLI harnesses, release packaging, and `self-update.mjs`. |

### Build & Verification Suite

```sh
pnpm install
pnpm exec playwright install chromium
make db-up
make check          # Full gate: Go race tests + archtest + lock-order tracer, TS typecheck, ESLint, unit tests, production build, and Playwright E2E
```

Additional distribution & development targets:

```sh
make cli            # Build host-platform ./server/bin/baton
make cli-dist       # Cross-compile all 6 OS/arch CLI binaries for /api/cli/* hosting
make desktop-build  # Build @baton/desktop Vite renderer and Electron main process
make desktop-dist   # Build CLI sidecars and package native Electron desktop installers
make release-dist   # Build versioned .tar.gz / .zip archives + SHA256SUMS for GitHub Releases
pnpm test:e2e       # Run Playwright E2E suite standalone
```

---

## Documentation, Governance & License

- [System & Product Design Specification (中文)](docs/architecture/design.md)
- [Architecture Governance Ledger & ADRs](docs/architecture/governance-ledger.md)
- [Single sign-on with OIDC (Keycloak example)](docs/guides/sso-keycloak.md)
- [Repository Engineering Rules (`AGENTS.md`)](AGENTS.md)
- [简体中文文档 (`README.zh-CN.md`)](README.zh-CN.md)
- [Contributing Guide](CONTRIBUTING.md)
- [Security Policy](SECURITY.md)
- Licensed under the [Apache License 2.0](LICENSE).

### Knowledge base & document discussions

A workspace with no docs or folders yet opens Docs on a short introduction (agents can read and edit docs, discussions can ask an agent to revise, version history) with a **New document** button. Organize workspace docs in nested folders via drag-and-drop, right-click context menus, inline folder quick-add, and a unified hierarchical move dialog. Document titles wrap across lines, local drafts remain recoverable on missing/revoked documents, the `/` insert menu matches English aliases, Chinese keywords, and pinyin (full syllables and initials such as `biaoti`/`bt`, `liebiao`/`lb`, `daima`/`dm`), list and task items expose dedicated drag handles (alongside the top-level block handle) for sibling reordering and an item menu (turn into another list type, duplicate, delete), the sidebar outline tracks the active heading as you scroll, and version history shows all grouped contributors alongside clickable provenance links. Deleting documents or folders requires a signed-in browser session by the creator, the creator of the authoring agent, or a workspace admin/owner; deleting a document or root comment cancels any active discussion runs in the same transaction and clears the reader's local draft for deleted documents.

Select text and choose **Comment** to open a draft in the discussion sidebar. Open threads and the currently active thread stay highlighted in the body, clicking a highlight focuses its thread, and clicking outside clears the active highlight. A thread that is not selected shows its first message and its reply count; selecting it (from the sidebar, its highlight, or a deep link) shows the whole thread with a single **Reply** action. **Resolve** and **Reopen** sit in the thread header. Members delete only their own messages, while owners and admins can delete any. When the quoted passage has been edited but its surrounding text is unchanged, the thread stays on the edited passage and shows **Text edited**; a passage that can no longer be found shows **Passage no longer found**. Use Enter or Cmd/Ctrl+Enter to send, Shift+Enter for a line break, and Esc to cancel. The document header shows the number of unresolved threads; resolved threads display who resolved them and reopen directly into the open tab.

Mention an agent in a discussion to ask it to edit the document. Baton posts its final reply in the same thread. The agent, including the Chief of Staff, can read issue data during this run. Issue creation and updates require a separate work context. Document readers can see the latest step, elapsed time, and full run log. The member who started the run can stop it.

Agent CLI commands accept multiline Markdown from `baton doc edit --new-file` or `baton doc update --content-file`. These inputs preserve both line breaks and intentional backslashes. MCP tools accept the Markdown as a string.

### Optional live document service

For local development, put `BATON_COLLAB_URL=http://127.0.0.1:8081`, a shared `BATON_COLLAB_SECRET`, and `BATON_COLLAB_INTERNAL_URL=http://127.0.0.1:8082` in the root `.env`. Start Go with these settings and run `make collab-dev` in a second terminal.

For a production upgrade, back up PostgreSQL and the collaboration state volume, apply the database migrations, and deploy one replica of the sidecar. Compose reads the service address and private Go listener settings from `deploy/.env.prod`. Generate the shared secret with `openssl rand -hex 32` and set `BATON_COLLAB_SECRET` there. Go keeps documents in solo mode when the secret is shorter than 32 bytes. Then run:

```sh
docker compose --env-file deploy/.env.prod -f deploy/docker-compose.prod.yml --profile collab up -d --build
```

For a binary deployment, verify `baton-collab.cjs` against the release's `SHA256SUMS` and run it with Node 22.13 or newer. Keep `BATON_COLLAB_STATE_DIR` on persistent storage, send SIGTERM before replacing the bundle, and retain the directory across upgrades. The Go listener for sidecar traffic and the sidecar port should only be accessible on the private network. Leaving either the service URL or shared secret unset on Go selects solo editing.

The browser opens one connection to the service and carries every open document on it. Up to three documents left within the last minute stay connected, so returning to one shows its current text at once. Go checks access for each document separately: revoking access to or archiving one document closes only that document on the connection. Upgrade Go and the sidecar together.
