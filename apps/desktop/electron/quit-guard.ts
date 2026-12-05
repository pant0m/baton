import type { MessageBoxOptions } from "electron";

export type QuitDialogLocale = "zh-CN" | "en";

/** The response index of the button that stops the runs; the other button cancels the quit. */
export const STOP_RUNS_RESPONSE = 1;

/** English for a preferred language starting with `en`, Simplified Chinese otherwise, as on first sign-in. */
export function resolveQuitDialogLocale(preferredLanguages: readonly string[]): QuitDialogLocale {
  return preferredLanguages[0]?.toLowerCase().startsWith("en") ? "en" : "zh-CN";
}

// The main process cannot load the views catalog, so this dialog keeps its own copy in both interface languages.
const quitDialogCopy = {
  "zh-CN": {
    title: "退出 Baton",
    message: (count: number) => `本机有 ${count} 个智能体运行正在进行。`,
    detail: "退出会停止内置守护进程，并中断这些运行。",
    cancel: "取消",
    stop: "停止运行并退出",
  },
  en: {
    title: "Quit Baton",
    message: (count: number) => count === 1
      ? "1 agent run is in progress on this machine."
      : `${count} agent runs are in progress on this machine.`,
    detail: "Quitting stops the built-in daemon and interrupts them.",
    cancel: "Cancel",
    stop: "Stop runs and quit",
  },
} satisfies Record<QuitDialogLocale, unknown>;

export function activeRunsQuitDialog(locale: QuitDialogLocale, activeRuns: number): MessageBoxOptions {
  const copy = quitDialogCopy[locale];
  return {
    type: "warning",
    title: copy.title,
    message: copy.message(activeRuns),
    detail: copy.detail,
    buttons: [copy.cancel, copy.stop],
    defaultId: 0,
    cancelId: 0,
    noLink: true,
  };
}

export interface QuitGuardOptions {
  /** Runs the built-in daemon is executing; 0 when it is disabled or stopped. */
  activeRunCount: () => number;
  /** Asks whether to stop the runs; resolves to true to quit. */
  confirmStopRuns: (activeRuns: number) => Promise<boolean>;
  shutdown: () => Promise<void>;
  exit: () => void;
  /** Called when the quit is cancelled, so the app keeps running in the background. */
  onCancel: () => void;
}

export interface QuitGuard {
  /** Handles Electron's `before-quit` event. */
  handleBeforeQuit(event: { preventDefault(): void }): void;
  /** Lets every later quit through, for a shutdown that another path (an update install) performs. */
  allowQuit(): void;
}

/**
 * Holds a quit while services shut down, and first asks for confirmation when the built-in daemon is executing
 * runs. A cancelled confirmation leaves the app running, and the next quit asks again.
 */
export function createQuitGuard(options: QuitGuardOptions): QuitGuard {
  let phase: "idle" | "confirming" | "quitting" = "idle";

  const quit = () => {
    phase = "quitting";
    void options.shutdown().finally(() => options.exit());
  };
  const cancel = () => {
    phase = "idle";
    options.onCancel();
  };

  return {
    handleBeforeQuit(event) {
      if (phase === "quitting") return;
      event.preventDefault();
      if (phase === "confirming") return;
      const activeRuns = options.activeRunCount();
      if (activeRuns <= 0) {
        quit();
        return;
      }
      phase = "confirming";
      // A dialog that fails to open keeps the app running rather than interrupting runs.
      options.confirmStopRuns(activeRuns).then(confirmed => (confirmed ? quit() : cancel()), cancel);
    },
    allowQuit() {
      phase = "quitting";
    },
  };
}
