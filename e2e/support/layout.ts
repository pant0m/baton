import { expect, type Locator, type Page } from "@playwright/test";

export const dialogViewports = [{ width: 1280, height: 800 }, { width: 760, height: 700 }] as const;

// jsdom has no layout, so clipping inside a scrollable dialog can only be caught in a real browser.
// Every check uses hit-testing: a control that paints but sits under the footer must fail.
export async function expectDialogControlReachable(dialog: Locator, control: Locator) {
  await control.scrollIntoViewIfNeeded();
  const target = await control.elementHandle();
  const state = await dialog.evaluate((node, element) => {
    const reachable = (candidate: Element | null) => {
      if (!candidate) return false;
      const rect = candidate.getBoundingClientRect();
      const hit = document.elementFromPoint(rect.left + Math.min(4, rect.width / 2), rect.top + rect.height / 2);
      return hit !== null && (hit === candidate || candidate.contains(hit));
    };
    return {
      overflow: node.scrollHeight - node.clientHeight,
      title: reachable(node.querySelector("h2")),
      control: reachable(element),
      // The footer's primary action must never be clipped; dialogs without a footer use their submit button.
      submit: reachable(node.querySelector("[data-dialog-footer] button") ?? node.querySelector("button[type=submit]")),
    };
  }, target);
  expect(state).toEqual({ overflow: 0, title: true, control: true, submit: true });
}

export async function expectDialogReachableAcrossViewports(page: Page, dialog: Locator, controls: Locator[]) {
  const original = page.viewportSize();
  for (const viewport of dialogViewports) {
    await page.setViewportSize(viewport);
    for (const control of controls) await expectDialogControlReachable(dialog, control);
  }
  if (original) await page.setViewportSize(original);
}
