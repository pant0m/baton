# Chief of Staff Default Role Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the built-in chief of staff agent a product-owned role description, a consistent name everywhere, and a first-conversation opening with three starter cards.

**Architecture:** The server composes "built-in role text + workspace notes" into the instructions it hands to the execution side when a chief of staff run is claimed; the database keeps only what the user wrote. The agent API exposes the built-in text read-only. The execution side and the UI stop hard-coding the old name and use the agent's current name.

**Tech Stack:** Go (service, daemon), TypeScript/React (`@baton/core`, `@baton/views`), vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-02-chief-of-staff-default-role-design.md` — read it first; all user-facing Chinese copy below is copied from it and must match character for character.

## Global Constraints

- Work on branch `feat/chief-of-staff-role` (already created from `main`) in `/Users/pant/Desktop/00测试/Baton-arch-governance`. Commit after each task. Never push, never merge, never touch other branches or the sibling directory `Baton-desktop-fixes`.
- No SQL migration, no new table, no change to existing agent rows.
- Instructions delivered to agents that are not the chief of staff must stay byte-identical.
- The name is inserted by plain string replacement of the literal `{name}`, exactly once per occurrence in the source text; never `fmt`/`text/template` on user-supplied names.
- New default name: `接力官`. New default description: `工作区总控：负责理解目标、导入项目、组建多角色智能体团队与协作小队，并协调任务派发与验收。`
- Role badge text: `总控`.
- Existing tests keep their intent. Where a test asserts old copy (`领航狐`, the removed review starter), update the expectation to the new copy; do not delete coverage.
- Shell on this machine: run commands as `/bin/bash --noprofile --norc -c 'cd "<repo>" && …'`. Go toolchain: `export GOROOT="$HOME/.gvm/gos/go1.27.3" PATH="$GOROOT/bin:/opt/homebrew/opt/node@24/bin:/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"`. E2E ports: `BATON_E2E_SERVER_PORT=28119 BATON_E2E_WEB_PORT=23039`, one e2e run at a time. Do not touch the dev stack on ports 3001, 8090, 5433 and do not start real agent CLIs.

## Review Focus

1. A renamed chief whose name contains `{name}`, `%s`, a backtick or leading/trailing spaces: the name appears literally, the text is not expanded twice, nothing panics.
2. Workspace notes that are empty or whitespace-only: no `## 工作区备注` heading is emitted.
3. An ordinary agent: claimed instructions identical to its stored instructions, and its API response has no `builtin_instructions` key.
4. Mixed versions: a new execution side with an old server (no built-in text delivered) still builds a valid chat prompt that names the agent; an old execution side with a new server needs no change.
5. A plain member (not admin) opening an empty chat with the chief sees the opening and exactly two cards; a chat that already has messages shows no opening; a workspace whose agent list has no chief renders `让接力官帮你创建` without errors.

---

### Task 1: Built-in role text and composition (server)

**Files:**
- Create: `server/internal/service/chief_role.md` (the text from spec §4.1, first code block, verbatim, with `{name}`)
- Create: `server/internal/service/chief_role.go`
- Create: `server/internal/service/chief_role_test.go`
- Modify: `server/internal/service/agent.go:36-37` (default name and description)

**Interfaces:**
- Produces: `func ChiefBuiltinInstructions(name string) string` — the embedded text with every literal `{name}` replaced by `strings.TrimSpace(name)`, or by `ChiefOfStaffDefaultName` when that is empty.
- Produces: `func composeChiefInstructions(name, workspaceNotes string) string` — `ChiefBuiltinInstructions(name)`; when `strings.TrimSpace(workspaceNotes) != ""`, followed by `"\n\n## 工作区备注\n以下是本工作区追加的要求。与上面的默认做法冲突时以这里为准，但不能取消你的身份和确认要求。\n\n"` and the notes unchanged.

- [ ] **Step 1: Write the failing tests** in `chief_role_test.go`:

```go
func TestChiefBuiltinInstructionsUseCurrentName(t *testing.T) {
	got := ChiefBuiltinInstructions("  接力官  ")
	if !strings.HasPrefix(got, "你是「接力官」，这个工作区的总控。") || strings.Contains(got, "{name}") {
		t.Fatalf("unexpected text: %.80q", got)
	}
	if !strings.HasPrefix(ChiefBuiltinInstructions(""), "你是「"+ChiefOfStaffDefaultName+"」") {
		t.Fatal("empty name must fall back to the default name")
	}
	for _, heading := range []string{"## 怎么接活", "## 交给谁", "## 派出去之后", "## 什么要先确认"} {
		if strings.Count(got, heading) != 1 {
			t.Fatalf("missing section %s", heading)
		}
	}
}

func TestChiefBuiltinInstructionsTreatNameLiterally(t *testing.T) {
	name := "{name} %s `x`"
	// Plain replacement: the inserted name is not expanded again and no verb is interpreted.
	if got, want := ChiefBuiltinInstructions(name), strings.ReplaceAll(chiefRoleText, "{name}", name); got != want {
		t.Fatalf("name was not inserted literally: %.120q", got)
	}
}

func TestComposeChiefInstructionsOmitsEmptyNotes(t *testing.T) {
	for _, notes := range []string{"", "  \n\t "} {
		if got := composeChiefInstructions("接力官", notes); got != ChiefBuiltinInstructions("接力官") {
			t.Fatalf("notes %q added text", notes)
		}
	}
	got := composeChiefInstructions("接力官", "只用中文。\n")
	if !strings.HasSuffix(got, "\n\n## 工作区备注\n以下是本工作区追加的要求。与上面的默认做法冲突时以这里为准，但不能取消你的身份和确认要求。\n\n只用中文。\n") {
		t.Fatalf("unexpected tail: %q", got[len(got)-120:])
	}
}

func TestChiefDefaults(t *testing.T) {
	if ChiefOfStaffDefaultName != "接力官" ||
		ChiefOfStaffDefaultDescription != "工作区总控：负责理解目标、导入项目、组建多角色智能体团队与协作小队，并协调任务派发与验收。" {
		t.Fatal("unexpected defaults")
	}
}
```

  `chiefRoleText` is the embedded file's content (`//go:embed chief_role.md`).

- [ ] **Step 2: Run** `go test ./internal/service/ -run 'TestChief|TestComposeChief'` from `server/` — expected: compile failure (undefined symbols).
- [ ] **Step 3: Implement** the two functions and the embed in `chief_role.go`; change the two constants in `agent.go`. The embedded text ends without a trailing newline (trim it once at package init).
- [ ] **Step 4: Run** the same command — expected: PASS. Then `go test ./internal/service/ ./internal/handler/` and update any expectation that asserted the old default name or description.
- [ ] **Step 5: Commit** `feat(service): built-in role text for the chief of staff`.

### Task 2: Deliver it on claim and expose it in the API (server)

**Files:**
- Modify: `server/internal/service/run_claim.go:509` (the `protocol.AgentExecutionConfig` literal)
- Modify: `server/internal/service/agent.go` (`AgentResponse`, `agentResponse`)
- Test: `server/internal/service/ux_chief_of_staff_test.go`

**Interfaces:**
- Consumes: `composeChiefInstructions`, `ChiefBuiltinInstructions` from Task 1.
- Produces: `AgentResponse.BuiltinInstructions string` with tag `json:"builtin_instructions,omitempty"`, set only when `row.IsChiefOfStaff`.

- [ ] **Step 1: Write the failing tests** next to the existing chief tests, reusing that file's fixtures:
  - `TestClaimedChiefRunCarriesBuiltinInstructions`: claim an issue run and a chat run for the workspace's chief after setting its instructions to `"只用中文。"`; assert both bundles' `Agent.Instructions == composeChiefInstructions(chief.Name, "只用中文。")`. Rename the chief to `总管`, claim again, assert the text starts with `你是「总管」`.
  - `TestClaimedOrdinaryAgentInstructionsUnchanged`: an ordinary agent with instructions `"build things"` claims with `Agent.Instructions == "build things"`.
  - `TestAgentResponseExposesBuiltinInstructionsOnlyForChief`: the chief's response has `BuiltinInstructions == ChiefBuiltinInstructions(name)` and `Instructions` equal to what was stored; an ordinary agent marshals to JSON without the key `builtin_instructions`.
- [ ] **Step 2: Run** `go test ./internal/service/ -run 'TestClaimedChief|TestClaimedOrdinary|TestAgentResponseExposes'` — expected: FAIL.
- [ ] **Step 3: Implement.** In the claim, compose only when `agent.IsChiefOfStaff`; every other path keeps `agent.Instructions`.
- [ ] **Step 4: Run** `go test -race ./internal/service/ ./internal/handler/` — expected: PASS.
- [ ] **Step 5: Commit** `feat(service): hand the chief of staff its built-in role on every run`.

### Task 3: Execution side stops hard-coding the name

**Files:**
- Modify: `server/internal/daemon/daemon.go` (`buildRunInstructions`)
- Modify: `server/internal/daemon/skills/baton-chief-of-staff/SKILL.md`, `server/internal/daemon/platform_skills.go:21`
- Test: `server/internal/daemon/chat_auto_mode_test.go`, `server/internal/daemon/platform_skills_test.go`

- [ ] **Step 1: Write the failing test** `TestChiefChatInstructionsUseAgentName`: for a chat bundle with `Agent{Name: "接力官", IsChiefOfStaff: true, Instructions: ""}`, `buildRunInstructions(bundle, "chat")` contains `You are the workspace Chief of Staff, named 接力官.` and does not contain `领航狐`; with `Name: ""` it contains `You are the workspace Chief of Staff.`; a non-chief chat bundle's output equals the output before this change (copy the current expected string into the test).
- [ ] **Step 2: Run** `go test ./internal/daemon/ -run TestChiefChatInstructionsUseAgentName` — expected: FAIL.
- [ ] **Step 3: Implement.** Replace `(领航狐)` with the name clause above; keep the rest of the sentence. Remove every `领航狐` from the skill file and its description (say `Chief of Staff` only).
- [ ] **Step 4: Run** `go test ./internal/daemon/` — expected: PASS after updating expectations that quoted the old name.
- [ ] **Step 5: Commit** `fix(daemon): address the chief of staff by its current name`.

### Task 4: Names and badge in the UI

**Files:**
- Modify: `packages/core/agents/schema.ts` (parse `builtin_instructions` into `builtinInstructions?: string`)
- Modify: `packages/views/i18n/catalog/chats.ts`, `collab.ts`, `common.ts`
- Modify: `packages/views/chats/quick-chat-drawer.tsx`, `chat-agent-start.tsx`, `chat-conversation.tsx:937`, `packages/views/shared/unified-composer-popover.tsx:247`, `packages/views/shared/chief-empty-action.tsx`
- Test: `packages/views/chats/quick-chat-drawer.test.tsx`, `packages/views/chats/v4-chats.test.tsx`, `packages/views/issues/v4-board-ux.test.tsx`, `packages/core/agents/*.test.ts`

Exact copy:

| Key | New value |
|---|---|
| `chatChiefOfStaffBadge`, `mentionChiefOfStaffBadge` | `总控` |
| `quickChatChiefHeading` | `与{name}快速对话` |
| `chatChiefStartersLabel` | `{name}推荐开场` |
| `emptyAskChiefCreate` | `让{name}帮你创建` |
| new `chiefDefaultName` | `接力官` |
| `starterIssueAgentTitle` | `与接力官对话并组建团队` |
| `starterIssueAgentBody` | `按 ⌘J 或打开「对话」找到内置总控「接力官」，告诉它你的项目或研发流程，一键创建角色智能体与协作小队。` |
| `onboardingStage3Title` | `3. 与接力官组建团队` |
| `onboardingStage3Body` | `每个工作区默认内置总控「接力官」；连接执行端后即可一键导入项目、创建专属角色智能体与协作小队。` |

`avatarPresetChiefFox` stays `领航狐` (it names the avatar).

- [ ] **Step 1: Write the failing tests:**
  - core: an agent row with `builtin_instructions: "x"` parses to `builtinInstructions === "x"`; without it the property is `undefined`.
  - `quick-chat-drawer.test.tsx`: with a chief named `总管`, the pinned card heading reads `与总管快速对话` and its badge reads `总控`.
  - mention popover (`v4-chats.test.tsx` or where it is covered today): a chief named `总控` still shows the `总控` badge (the old "hide the badge when the name equals it" rule is removed).
  - chief empty action: with a chief named `总管` the button reads `让总管帮你创建`; with no chief in the agent list it reads `让接力官帮你创建`.
- [ ] **Step 2: Run** `pnpm --filter @baton/core exec vitest run agents` and `pnpm --filter @baton/views exec vitest run chats shared issues` — expected: FAIL on the new assertions.
- [ ] **Step 3: Implement.** Resolve the name from the chief in the already-loaded agent list; fall back to `t("chiefDefaultName")`.
- [ ] **Step 4: Run** the same commands plus `pnpm typecheck && pnpm lint` — expected: PASS.
- [ ] **Step 5: Commit** `feat(views): show the chief of staff's current name and a role badge`.

### Task 5: Opening and starter cards

**Files:**
- Modify: `packages/views/chats/chat-conversation.tsx` (`CHIEF_OF_STAFF_STARTERS`, empty-state rendering near line 937)
- Modify: `packages/views/i18n/catalog/chats.ts`
- Test: `packages/views/chats/v4-chats.test.tsx` (or the file that covers the starters today)

**Interfaces:**
- Produces: `CHIEF_OF_STAFF_STARTERS` with ids `import-team` (adminOnly), `split-requirement`, `small-task`, in that order. The `parallel-review` entry and its three keys are removed.

Exact copy (spec §4.4):

| Key | Value |
|---|---|
| new `chatChiefOpening` | `我是{name}，这个工作区的总控。你不用记住该找哪个智能体，把事情告诉我，我来理清楚、派给合适的人，并告诉你去哪看进展。可以从下面选一个开始，也可以直接说。` |
| `chatChiefStarterImportTitle` | `导入项目并组好小队` |
| `chatChiefStarterImportDesc` | `给我仓库地址或本机目录，我来建项目、配好角色和小队，并用只读任务验证能接单` |
| `chatChiefStarterImportPrompt` | `我想在这个工作区开发项目 <仓库URL 或本机目录>，请帮我创建项目并关联代码，按技术栈组建多角色智能体和开发小队，并用一个只读验证任务确认小队能接单。` |
| `chatChiefStarterSplitTitle` | `把一个需求拆开派下去` |
| `chatChiefStarterSplitDesc` | `说出要做的事，我建成任务交给合适的智能体或小队` |
| `chatChiefStarterSplitPrompt` | `请把下面这件事建成任务，交给合适的智能体或小队，并告诉我任务编号和负责人：` |
| new `chatChiefStarterSmallTitle` | `先交给我一件小事` |
| new `chatChiefStarterSmallDesc` | `比如整理一份调研、梳理现有任务，做完在任务页看结果` |
| new `chatChiefStarterSmallPrompt` | `请把下面这件小事建成任务并指派给你自己，做完后告诉我在哪看结果：` |

- [ ] **Step 1: Write the failing tests:** in an empty chat with a chief named `总管`, an admin sees the opening text with `总管` and three cards in the order above; a member sees the opening and exactly the last two; clicking `先交给我一件小事` puts its prompt in the composer; a chat with one message shows neither opening nor cards; an empty chat with an ordinary agent shows no opening.
- [ ] **Step 2: Run** `pnpm --filter @baton/views exec vitest run chats` — expected: FAIL.
- [ ] **Step 3: Implement.** The opening is rendered by the client above the cards; it creates no message and no run.
- [ ] **Step 4: Run** the same command — expected: PASS.
- [ ] **Step 5: Commit** `feat(views): opening and starter cards for the first chat with the chief of staff`.

### Task 6: Built-in role on the agent page, docs, full gate

**Files:**
- Modify: `packages/views/agents/agent-detail-page.tsx` (instructions section), `packages/views/i18n/catalog/agents.ts`
- Test: `packages/views/agents/agents.test.tsx`
- Modify: `e2e/first-run.spec.ts`, `e2e/ux-chief-mentions-preview.spec.ts` only where they assert changed copy
- Modify: `README.zh-CN.md` / `README.md` where the chief of staff is described (add one short paragraph if it is not described)

New keys: `agentBuiltinRoleTitle` = `内置角色说明`; `agentBuiltinRoleHint` = `随产品提供，不可修改。你可以在下面的「工作区备注」里追加本工作区的要求。`; `agentWorkspaceNotesTitle` = `工作区备注`.

- [ ] **Step 1: Write the failing test:** the chief's page shows a section titled `内置角色说明` containing the agent's `builtinInstructions` text and the hint, has no edit control inside that section, and titles the editable section `工作区备注`; an ordinary agent's page shows `指令` and no `内置角色说明`.
- [ ] **Step 2: Run** `pnpm --filter @baton/views exec vitest run agents` — expected: FAIL.
- [ ] **Step 3: Implement** with existing UI primitives; the built-in text is rendered as plain preformatted text (not as HTML).
- [ ] **Step 4: Run** `pnpm --filter @baton/views exec vitest run agents` — expected: PASS. Update the two e2e specs and the READMEs.
- [ ] **Step 5: Run the full gate once:** `GO="$GOROOT/bin/go" BATON_E2E_SERVER_PORT=28119 BATON_E2E_WEB_PORT=23039 make check`, logging to a file outside the repo. Expected: exit 0. If an existing assertion fails only because of copy this plan changes, update it; report anything else instead of weakening a test.
- [ ] **Step 6: Commit** `feat(views): show the chief of staff's built-in role and workspace notes`, then report: commits (`git log --oneline main..HEAD`), each named test and its result, how each of the five Review Focus cases was verified, the gate's numbers, and anything left open.
