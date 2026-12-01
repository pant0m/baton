import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { issue, mountIssues, project } from "./issue-test-support";
import { IssueEnvironmentsSection } from "./issue-environments-section";
import { IssuePage } from "./issue-page";

const timestamp = "2026-12-01T10:00:00Z";
const issueRecord = issue(77, "todo", { project_id: project.id });

test("renders running, starting, exited, and unstarted spec environments with controls and live log modal", async () => {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

  let logVersion = 1;
  const environments = [
    {
      id: "env-running",
      workspace_id: "one",
      issue_id: issueRecord.id,
      run_id: "run-1",
      runtime_id: "rt-1",
      local_key: "web",
      name: "web",
      label: "Frontend Preview",
      kind: "http",
      url: "http://localhost:3100",
      port: 3100,
      state: "running",
      detail: "Listening on :3100",
      log_excerpt: "",
      controllable: true,
      started_at: timestamp,
      ended_at: null,
      created_at: timestamp,
      updated_at: timestamp,
    },
    {
      id: "env-starting",
      workspace_id: "one",
      issue_id: issueRecord.id,
      run_id: null,
      runtime_id: "rt-1",
      local_key: "worker",
      name: "worker",
      label: "Queue Worker",
      kind: "process",
      url: "",
      port: 0,
      state: "starting",
      detail: "Booting worker...",
      log_excerpt: "",
      controllable: true,
      started_at: timestamp,
      ended_at: null,
      created_at: timestamp,
      updated_at: timestamp,
    },
    {
      id: "env-exited",
      workspace_id: "one",
      issue_id: issueRecord.id,
      run_id: null,
      runtime_id: "rt-1",
      local_key: "api",
      name: "api",
      label: "API Server",
      kind: "http",
      url: "",
      port: 8080,
      state: "exited",
      detail: "Exit code 1",
      log_excerpt: "Error: EADDRINUSE: address already in use :::8080",
      controllable: true,
      started_at: timestamp,
      ended_at: timestamp,
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];

  const specs = [
    {
      name: "storybook",
      label: "Storybook Docs",
      command: "pnpm storybook -p 6006 --no-open",
      port: 6006,
      runtime_id: "rt-1",
      machine_name: "Build station",
    },
  ];

  const { writes } = mountIssues(
    <IssueEnvironmentsSection issueId={issueRecord.id} projectId={project.id} />,
    {
      respond: (url, method) => {
        if (url.pathname === `/api/issues/${issueRecord.id}/environments` && method === "GET") {
          return Response.json({ environments, specs });
        }
        if (url.pathname === `/api/issues/${issueRecord.id}/environments/control` && method === "POST") {
          return Response.json({ ok: true });
        }
        if (url.pathname === `/api/issues/${issueRecord.id}/environments/env-running/logs` && method === "GET") {
          const text = `Vite ready v${logVersion} at http://localhost:3100`;
          logVersion += 1;
          return Response.json({
            environment_id: "env-running",
            name: "web",
            logs: text,
            truncated: true,
          });
        }
        return undefined;
      },
    },
  );

  const section = within(await screen.findByRole("region", { name: t("issueEnvHeading") }));

  // Status badges across all 4 states
  expect(section.getByText(t("issueEnvStateRunning"))).toBeTruthy();
  expect(section.getByText(t("issueEnvStateStarting"))).toBeTruthy();
  expect(section.getByText(t("issueEnvStateExited"))).toBeTruthy();
  expect(section.getByText(t("issueEnvStateStopped"))).toBeTruthy();

  // Clickable preview URL on running environment
  const previewLink = section.getByRole("link", { name: "http://localhost:3100" });
  expect(previewLink.getAttribute("href")).toBe("http://localhost:3100");
  expect(previewLink.getAttribute("target")).toBe("_blank");

  // Crash log_excerpt preview on exited state
  expect(section.getByText(t("issueEnvCrashExcerptLabel"))).toBeTruthy();
  expect(section.getByText("Error: EADDRINUSE: address already in use :::8080")).toBeTruthy();

  // Unstarted spec shows .baton/environments.toml command before user starts it
  expect(section.getByText("pnpm storybook -p 6006 --no-open")).toBeTruthy();
  const startSpecBtn = section.getByRole("button", { name: t("issueEnvActionStartNamed", { name: "Storybook Docs" }) });
  expect(startSpecBtn.getAttribute("title")).toBe(
    t("issueEnvCommandTitle", { command: "pnpm storybook -p 6006 --no-open" }),
  );
  fireEvent.click(startSpecBtn);
  await vi.waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/issues/${issueRecord.id}/environments/control`,
      method: "POST",
      body: { action: "start", name: "storybook", runtime_id: "rt-1" },
    }),
  );

  // Restart and Stop controls on running environment
  fireEvent.click(section.getByRole("button", { name: t("issueEnvActionRestartNamed", { name: "Frontend Preview" }) }));
  await vi.waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/issues/${issueRecord.id}/environments/control`,
      method: "POST",
      body: { action: "restart", name: "web", environment_id: "env-running", runtime_id: "rt-1" },
    }),
  );

  fireEvent.click(section.getByRole("button", { name: t("issueEnvActionStopNamed", { name: "Frontend Preview" }) }));
  await vi.waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/issues/${issueRecord.id}/environments/control`,
      method: "POST",
      body: { action: "stop", name: "web", environment_id: "env-running", runtime_id: "rt-1" },
    }),
  );

  // Open live log dialog, inspect truncated notice, refresh logs, and copy logs
  fireEvent.click(section.getByRole("button", { name: t("issueEnvActionLogsNamed", { name: "Frontend Preview" }) }));
  const dialog = within(
    await screen.findByRole("dialog", { name: t("issueEnvLogDialogTitle", { name: "Frontend Preview" }) }),
  );
  expect(await dialog.findByText("Vite ready v1 at http://localhost:3100")).toBeTruthy();
  expect(dialog.getByText(t("issueEnvLogTruncated"))).toBeTruthy();

  fireEvent.click(dialog.getByRole("button", { name: t("issueEnvLogRefresh") }));
  expect(await dialog.findByText("Vite ready v2 at http://localhost:3100")).toBeTruthy();

  fireEvent.click(dialog.getByRole("button", { name: t("issueEnvLogCopy") }));
  expect(await dialog.findByRole("button", { name: t("issueEnvLogCopied") })).toBeTruthy();
  expect(writeText).toHaveBeenCalledWith("Vite ready v2 at http://localhost:3100");
});

test("issue sidebar shows collapsible .baton/environments.toml discovery hint when a project is linked", async () => {
  mountIssues(<IssuePage issue={issueRecord.identifier} apiBase="https://baton.test" />, {
    issues: [issueRecord],
    respond: (url, method) => {
      if (url.pathname === `/api/issues/${issueRecord.id}/environments` && method === "GET") {
        return Response.json({ environments: [], specs: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/usage`) {
        return Response.json({
          totals: {
            run_count: 0, retry_count: 0, input_tokens: 0, output_tokens: 0,
            cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 0, cost_usd: null, cost_missing_runs: 0,
          },
          by_agent: [],
        });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/runs`) {
        return Response.json({ runs: [], next_cursor: null });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/children`) {
        return Response.json({ issues: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/comments`) {
        return Response.json({ comments: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/activities`) {
        return Response.json({ activities: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/summons`) {
        return Response.json({ summons: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/dependencies`) {
        return Response.json({ waiting_on: [], blocking: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/attachments`) {
        return Response.json({ attachments: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/pull-requests`) {
        return Response.json({ pull_requests: [] });
      }
      if (url.pathname === "/api/workspace/code-settings") {
        return Response.json({ pr_sidebar_enabled: true });
      }
      if (url.pathname === "/api/quick-actions") {
        return Response.json({ quick_actions: [] });
      }
      if (url.pathname === "/api/pins") {
        return Response.json({ pins: [] });
      }
      if (url.pathname === "/api/agents/workload") {
        return Response.json({ agents: [] });
      }
      return undefined;
    },
  });

  const section = within(await screen.findByRole("region", { name: t("issueEnvHeading") }));
  const toggle = section.getByRole("button", { name: t("issueEnvDiscoverToggle") });
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(section.getByText(".baton/environments.toml")).toBeTruthy();
  expect(section.getByText(t("issueEnvDiscoverHint"))).toBeTruthy();
});
