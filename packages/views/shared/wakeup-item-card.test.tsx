// @vitest-environment jsdom
import { ApiError, MAX_WAKEUP_INTERVAL_MINUTES, type Wakeup } from "@baton/core";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { WakeupItemCard } from "./wakeup-item-card";

afterEach(cleanup);

function makeWakeup(overrides: Partial<Wakeup> = {}): Wakeup {
  return {
    id: "wakeup-1",
    workspaceId: "ws-1",
    issueId: null,
    chatId: "chat-1",
    agentId: "agent-1",
    createdByType: "agent",
    createdById: "agent-1",
    prompt: "Check CI every 15m",
    summary: "Watch CI build",
    kind: "condition",
    condition: {
      type: "periodic",
      issueId: null,
      issueIdentifier: "",
      issueTitle: "",
      statuses: [],
      prStates: [],
      runId: null,
      memberId: null,
      agentId: null,
      outcomes: [],
      assigneeType: "unknown",
      assigneeId: null,
      labelId: null,
      intervalMinutes: 15,
      dailyTime: "",
      timeZone: "",
    },
    mode: "repeat",
    maxFires: 20,
    fireCount: 1,
    deadlineAction: "end",
    nextFireAt: "2026-12-04T11:00:00Z",
    firedReason: "periodic",
    observed: "",
    createdRunId: null,
    fireAt: "2026-12-05T11:00:00Z",
    status: "pending",
    firedRunId: null,
    failureReason: "",
    lastCheckinAt: null,
    lastCheckinNote: "",
    createdAt: "2026-12-04T10:00:00Z",
    updatedAt: "2026-12-04T10:15:00Z",
    ...overrides,
  };
}

it("offers the 30-minute shortcut only for time wakeups", () => {
  const onReschedule30m = vi.fn();
  function card(wakeup: Wakeup) {
    return <ul><WakeupItemCard wakeup={wakeup} slug="acme" onReschedule30m={onReschedule30m}
      onUpdate={vi.fn()} onCancel={vi.fn()} onDelete={vi.fn()} busy={false} /></ul>;
  }
  const periodic = makeWakeup();
  const { rerender } = render(card(periodic));
  const name = t("wakeupReschedule30m");
  expect(screen.queryByRole("button", { name })).toBeNull();
  rerender(card(makeWakeup({ condition: { ...periodic.condition!, type: "member_comment", intervalMinutes: 0 } })));
  expect(screen.queryByRole("button", { name })).toBeNull();
  rerender(card(makeWakeup({ kind: "time", condition: null, mode: "once" })));
  fireEvent.click(screen.getByRole("button", { name }));
  expect(onReschedule30m).toHaveBeenCalledOnce();
});

describe("WakeupItemCard silent check-in display", () => {
  it("renders lastCheckinNote when present", () => {
    render(
      <ul>
        <WakeupItemCard
          wakeup={makeWakeup({
            lastCheckinAt: "2026-12-04T10:15:00Z",
            lastCheckinNote: "Build still green, no alerts",
          })}
          slug="acme"
          onReschedule30m={vi.fn()}
          onUpdate={vi.fn().mockResolvedValue(undefined)}
          onCancel={vi.fn()}
          onDelete={vi.fn()}
          busy={false}
        />
      </ul>,
    );

    expect(screen.getByText(/Build still green, no alerts/)).toBeTruthy();
  });

  it("renders quiet check-in fallback when lastCheckinAt is set without a note", () => {
    render(
      <ul>
        <WakeupItemCard
          wakeup={makeWakeup({
            lastCheckinAt: "2026-12-04T10:15:00Z",
            lastCheckinNote: "",
          })}
          slug="acme"
          onReschedule30m={vi.fn()}
          onUpdate={vi.fn().mockResolvedValue(undefined)}
          onCancel={vi.fn()}
          onDelete={vi.fn()}
          busy={false}
        />
      </ul>,
    );

    expect(screen.getByText(/最近一次检查无异常|Last silent check-in: nothing to report/)).toBeTruthy();
  });
});

it("changes the check interval of an interval-based periodic wakeup within the creation limits", async () => {
  const onUpdate = vi.fn().mockResolvedValue(undefined);
  function card(wakeup: Wakeup) {
    return <ul><WakeupItemCard wakeup={wakeup} slug="acme" onReschedule30m={vi.fn()}
      onUpdate={onUpdate} onCancel={vi.fn()} onDelete={vi.fn()} busy={false} /></ul>;
  }
  const periodic = makeWakeup();
  const { rerender } = render(card(periodic));
  fireEvent.click(screen.getByRole("button", { name: t("wakeupChangeInterval") }));
  const input = screen.getByLabelText(t("wakeupIntervalMinutes")) as HTMLInputElement;
  expect(input.value).toBe("15");
  expect(input.min).toBe("1");
  expect(input.max).toBe(String(MAX_WAKEUP_INTERVAL_MINUTES));
  expect(screen.getByText(t("wakeupIntervalRange", { max: MAX_WAKEUP_INTERVAL_MINUTES }))).toBeTruthy();
  fireEvent.change(input, { target: { value: "45" } });
  fireEvent.click(screen.getByRole("button", { name: t("wakeupIntervalSave") }));
  await waitFor(() => expect(onUpdate).toHaveBeenCalledWith({ intervalMinutes: 45 }));
  await waitFor(() => expect(screen.queryByLabelText(t("wakeupIntervalMinutes"))).toBeNull());

  // A daily check, an event rule and an ended wakeup have no interval to change.
  for (const wakeup of [
    makeWakeup({ condition: { ...periodic.condition!, intervalMinutes: 0, dailyTime: "09:00", timeZone: "UTC" } }),
    makeWakeup({ condition: { ...periodic.condition!, type: "member_comment", intervalMinutes: 0 } }),
    makeWakeup({ status: "expired" }),
  ]) {
    rerender(card(wakeup));
    expect(screen.queryByRole("button", { name: t("wakeupChangeInterval") })).toBeNull();
  }
});

it("says when a new interval would put the next check after the end time", async () => {
  const onUpdate = vi.fn().mockRejectedValue(new ApiError("the end time must follow the next periodic check", {
    status: 400, code: "validation", field: "fire_at",
  }));
  render(<ul><WakeupItemCard wakeup={makeWakeup()} slug="acme" onReschedule30m={vi.fn()}
    onUpdate={onUpdate} onCancel={vi.fn()} onDelete={vi.fn()} busy={false} /></ul>);
  fireEvent.click(screen.getByRole("button", { name: t("wakeupChangeInterval") }));
  const input = screen.getByLabelText(t("wakeupIntervalMinutes"));
  fireEvent.change(input, { target: { value: "600" } });
  fireEvent.click(screen.getByRole("button", { name: t("wakeupIntervalSave") }));
  expect((await screen.findByRole("alert")).textContent).toBe(t("wakeupIntervalPastEnd"));
  expect(input.getAttribute("aria-invalid")).toBe("true");
  // Editing the value clears the stale message.
  fireEvent.change(input, { target: { value: "30" } });
  expect(screen.queryByRole("alert")).toBeNull();
});
