# Evidence of Done for Runs Implementation Plan

**Goal** — Show what evidence backs each finished issue run, make the plugin "check without a command" gate actually require a passing check, and carry a failed check into the next run while stopping on a repeated failure.

**Architecture** — The executor keeps running checks and repair turns as today. It adds the required-evidence gate after the existing checks, compares failure fingerprints between repair turns, and reports the changed files of a run that failed a check. The server computes the evidence level once inside the existing finish transaction and stores it on the run row (migration 108), returns it on every run read, and hands the previous check failure to the next run of the issue in the claim bundle. CI reports compare the new failure with the one that started the last CI fix run. All new behaviour reuses the existing verification results, failure codes, run failure notification and run cards.

**Spec** — `docs/superpowers/specs/2026-12-06-evidence-of-done-design.md`, sections 4.1–4.3 and the recommended choices in section 8. Sections 4.4 and 4.5 are out of scope.

### Task 1 — Failure fingerprint and evidence level as pure functions

- Test that timestamps, durations and absolute paths do not change a fingerprint, that check names and output do, and that a non-check failure uses its failure code.
- Test the evidence matrix: checks passed or failed, blocking failure, no change in an isolated worktree, comments or deliverables, chat and unfinished runs.
- Add `protocol.FailureFingerprint` (shared by executor and server) and `service.RunEvidenceLevel`.

### Task 2 — Store and return the evidence level

- Test that finishing a run stores the level and the passed-check count, and that run reads, comparison, `baton run show` and the MCP tool return them.
- Add migration 108 (`evidence`, `evidence_checks`, `failed_changed_files` on `runs`), compute the level in the finish transaction from the request, the run diff, comments with `source_run_id` and deliverable versions written by the agent during the run.

### Task 3 — Required-evidence plugin gate

- Test that a hook declaring a check without a command fails a code-changing run with `verification_missing` (permanent, no retry), leaves runs without changes alone, and passes when a command check passed.
- Extract the declared checks next to the prompt hooks, enforce them after the existing checks, and record each missing check as a failed result that says no command is configured. Map the new failure code to a public message in both languages.
- Rewrite the built-in template description. Add a client-side hook summary that lists commands and instruction text separately, shown when installing a template or Git plugin and when binding plugins to an agent. Add the upgrade note.

### Task 4 — Carry the previous failure and stop on repeats

- Test that a repair turn with the same fingerprint as the previous turn stops with `verification_repeated`, that different failures continue to the cap, and that the executor reports changed files of a failed check run.
- Test that the next run of the issue (member retry, re-assignment, CI fix) gets the failed checks, exit codes, output tail and changed files in its bundle and prompt.
- Test that a CI failure identical to the one that started the last CI fix run does not start another fix and notifies the triggering member and the issue owner with the check's expected and actual result; the run failure notification does the same for a run that stopped on a repeat.

### Task 5 — Interface

- Test the zod parsing of `evidence` (unknown values fall back to `self_reported`, missing means no level).
- Show the level on the timeline run card, the run detail header, next to the delivery on the review card (with a note beside the approve button for `self_reported` and `no_change`) and in run comparison.

### Task 6 — Documentation and verification

- Update both READMEs and `docs/architecture/design.md`. Extend one e2e spec for the evidence badge. Run the Go packages touched with `-race`, migrations, the TS package tests, typecheck, lint and repository lint rules.
