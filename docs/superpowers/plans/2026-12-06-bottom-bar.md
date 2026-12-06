# Bottom Bar Implementation Plan

**Goal**  
Give wide windows a fixed 32px bar under the content: agent activity on the left, quick chat tabs and entry points on the right. Narrow windows keep the floating launcher.

**Architecture**  
Frontend only. The bar is a new entry point to the existing quick chat drawer and its provider, not a second implementation. Counts come from the existing agent workload query; tabs come from the existing chat list and chat summary queries. Realtime events already invalidate all three. Opened and closed tabs live in a local store keyed by user and workspace. Popovers reuse the `Menu` primitive, which renders its panel only while open.

**Spec**  
docs/superpowers/specs/2026-12-06-bottom-bar-design.md. The recommended choices in section 7 are approved.

## Task 1 — Tab selection and local record

- Test a pure function that turns the chat list, local record, active drawer chat and capacity into visible tabs, the overflow list and the closed tabs that should come back.
- A closed tab returns when the chat starts replying, gains an unread reply or is updated after it was closed, or when it is opened again in the drawer.
- Add a persisted store in `packages/core/chats` beside the composer preferences, validated with zod and capped per workspace.

## Task 2 — Drawer anchoring and tab toggling

- Test the provider: clicking the active tab closes the drawer, another tab switches, and an anchor offset is kept only for the open that set it.
- Place the drawer above the bar on wide windows and horizontally above its trigger.

## Task 3 — The bar

- Test wiring: counts and their links, the three tab states, switching and collapsing, a closed tab returning on a new reply, the overflow menu, the history menu, the chats page hiding the right half, guests getting no bar.
- Render the bar from the app shell; hide the floating launcher at the same breakpoint. Expose the bar height as a CSS variable so bottom-anchored elements (sticky comment composer, batch toolbar, loading notice, chat page height, document side panel) stay clear of it.
- Hand focus back to the triggering control when the drawer closes.

## Task 4 — Document and verify

- Update both READMEs and `docs/architecture/design.md` where they describe the quick chat launcher.
- Update the e2e specs that click the floating launcher at desktop width. Add an e2e flow: start a chat, leave the chat page, see the replying tab turn unread, open it, see the unread mark clear; narrow window shows the launcher.
- Run typecheck, lint, lint-rule tests, the core and views unit tests, the touched Playwright specs and the bundle check against an isolated PostgreSQL 17 instance.
