import { expect, type Page } from "@playwright/test";

export type ThemeMode = "light" | "dark";

export interface A11yAuditReport {
  theme: ThemeMode;
  unlabeledControls: string[];
  ariaHiddenFocusable: string[];
  positiveTabIndex: string[];
  nonHitTestableDisabledButtons: string[];
  contrastViolations: string[];
  horizontalOverflowPx: number;
}

export async function setThemeMode(page: Page, theme: ThemeMode) {
  await page.evaluate((mode) => {
    const freeze = document.createElement("style");
    freeze.textContent = "*, *::before, *::after { transition: none !important; animation-duration: 0s !important; }";
    document.head.appendChild(freeze);
    document.documentElement.dataset.theme = mode;
    // Force synchronous style & layout flush with transitions disabled so getComputedStyle reads settled theme colors.
    void document.documentElement.offsetHeight;
    freeze.remove();
    void document.documentElement.offsetHeight;
  }, theme);
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
}

export async function auditPageA11y(page: Page, theme: ThemeMode): Promise<A11yAuditReport> {
  await setThemeMode(page, theme);

  return page.evaluate((currentTheme) => {
    const openDialogs = [...document.querySelectorAll<HTMLDialogElement>("dialog[open]")].filter((dlg) => {
      const style = getComputedStyle(dlg);
      const rect = dlg.getBoundingClientRect();
      return style.display !== "none" && style.visibility !== "hidden" && rect.width > 0 && rect.height > 0;
    });
    // When a modal <dialog> is open in the top layer, background content outside it is inert.
    const scopeRoot: Element = openDialogs.length > 0 ? openDialogs[openDialogs.length - 1]! : document.body;

    const describeNode = (el: Element): string => {
      const tag = el.tagName.toLowerCase();
      const role = el.getAttribute("role");
      const id = el.id ? `#${el.id}` : "";
      const testId = el.getAttribute("data-testid") ? `[data-testid="${el.getAttribute("data-testid")}"]` : "";
      const cls = typeof el.className === "string" && el.className.trim()
        ? `.${el.className.trim().split(/\s+/u).slice(0, 3).join(".")}`
        : "";
      const snippet = (el.textContent ?? "").replace(/\s+/gu, " ").trim().slice(0, 32);
      return `${tag}${id}${testId}${role ? `[role="${role}"]` : ""}${cls}${snippet ? ` ("${snippet}")` : ""}`;
    };

    const isVisible = (el: Element): boolean => {
      if (el.closest("[inert]")) return false;
      // Content the browser skips rendering, such as a closed <details>, still has a layout box, but its styles
      // are not refreshed with the theme until it is shown.
      if (!el.checkVisibility()) return false;
      let cur: Element | null = el;
      while (cur) {
        const st = getComputedStyle(cur);
        if (st.display === "none" || st.visibility === "hidden" || Number(st.opacity) === 0) return false;
        cur = cur.parentElement;
      }
      const rect = el.getBoundingClientRect();
      return rect.width > 0 && rect.height > 0;
    };

    const isDisabledControl = (el: Element): boolean => {
      if (el.matches(":disabled") || el.getAttribute("aria-disabled") === "true") return true;
      const disabledAncestor = el.closest("button:disabled, fieldset:disabled, [aria-disabled='true']");
      return Boolean(disabledAncestor && scopeRoot.contains(disabledAncestor));
    };

    const subtreeText = (root: Element): string => {
      const parts: string[] = [];
      const walk = (node: Node) => {
        if (node.nodeType === Node.TEXT_NODE) {
          if (node.nodeValue) parts.push(node.nodeValue);
          return;
        }
        if (node.nodeType !== Node.ELEMENT_NODE) return;
        const el = node as Element;
        if (el.getAttribute("aria-hidden") === "true") return;
        const st = getComputedStyle(el);
        if (st.display === "none" || st.visibility === "hidden") return;
        const ariaLabel = el.getAttribute("aria-label")?.trim();
        if (ariaLabel) {
          parts.push(ariaLabel);
          return;
        }
        if (el.tagName === "IMG") {
          const alt = el.getAttribute("alt")?.trim();
          if (alt) parts.push(alt);
          return;
        }
        if (el.tagName === "SVG" || el.tagName === "svg") {
          const svgTitle = el.querySelector("title")?.textContent?.trim();
          if (svgTitle) parts.push(svgTitle);
          return;
        }
        for (const child of el.childNodes) walk(child);
      };
      for (const child of root.childNodes) walk(child);
      return parts.join(" ").replace(/\s+/gu, " ").trim();
    };

    const accessibleName = (el: Element): string => {
      const labelledBy = el.getAttribute("aria-labelledby")?.trim();
      if (labelledBy) {
        const resolved = labelledBy
          .split(/\s+/u)
          .map((id) => document.getElementById(id)?.textContent?.trim() ?? "")
          .filter(Boolean)
          .join(" ")
          .trim();
        if (resolved) return resolved;
      }
      const ariaLabel = el.getAttribute("aria-label")?.trim();
      if (ariaLabel) return ariaLabel;

      if (
        el instanceof HTMLInputElement ||
        el instanceof HTMLTextAreaElement ||
        el instanceof HTMLSelectElement
      ) {
        if (el.labels && el.labels.length > 0) {
          const labelText = [...el.labels].map((l) => l.textContent?.trim() ?? "").filter(Boolean).join(" ").trim();
          if (labelText) return labelText;
        }
        if (el instanceof HTMLInputElement && ["button", "submit", "reset"].includes(el.type)) {
          return el.value.trim();
        }
        return "";
      }

      const role = el.getAttribute("role");
      if (el.tagName === "DIALOG" || role === "dialog" || role === "alertdialog" || role === "combobox" || role === "textbox") {
        return "";
      }
      return subtreeText(el);
    };

    const unlabeledControls: string[] = [];
    const interactiveSelector = [
      "button",
      "a[href]",
      "input:not([type='hidden'])",
      "select",
      "textarea",
      "summary",
      "dialog[open]",
      "[role='button']",
      "[role='link']",
      "[role='tab']",
      "[role='menuitem']",
      "[role='menuitemcheckbox']",
      "[role='menuitemradio']",
      "[role='option']",
      "[role='combobox']",
      "[role='switch']",
      "[role='checkbox']",
      "[role='radio']",
      "[role='dialog']",
      "[role='alertdialog']",
    ].join(", ");

    const candidates = scopeRoot.matches(interactiveSelector)
      ? [scopeRoot, ...scopeRoot.querySelectorAll(interactiveSelector)]
      : [...scopeRoot.querySelectorAll(interactiveSelector)];

    for (const el of candidates) {
      if (!isVisible(el)) continue;
      if (el.closest("[aria-hidden='true']")) continue;
      if (el.getAttribute("role") === "presentation" || el.getAttribute("role") === "none") continue;
      if (!accessibleName(el)) {
        unlabeledControls.push(describeNode(el));
      }
    }

    // WCAG 4.1.2: aria-hidden subtrees must not contain keyboard-focusable elements.
    const ariaHiddenFocusable: string[] = [];
    const focusableSelector = "button:not(:disabled), a[href], input:not([type='hidden']):not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex='-1'])";
    for (const hiddenRoot of scopeRoot.querySelectorAll("[aria-hidden='true']")) {
      if (hiddenRoot.closest("[inert]")) continue;
      const focusables = hiddenRoot.matches(focusableSelector)
        ? [hiddenRoot, ...hiddenRoot.querySelectorAll(focusableSelector)]
        : [...hiddenRoot.querySelectorAll(focusableSelector)];
      for (const el of focusables) {
        if ((el as HTMLElement).tabIndex >= 0 && isVisible(el)) {
          ariaHiddenFocusable.push(describeNode(el));
        }
      }
    }

    // No positive tabindex (breaks natural focus order).
    const positiveTabIndex: string[] = [];
    for (const el of scopeRoot.querySelectorAll("[tabindex]")) {
      if (!isVisible(el)) continue;
      const raw = Number(el.getAttribute("tabindex"));
      if (Number.isFinite(raw) && raw > 0) {
        positiveTabIndex.push(`${describeNode(el)} [tabindex=${raw}]`);
      }
    }

    // DESIGN.md: disabled buttons stay hit-testable (no pointer-events-none).
    const nonHitTestableDisabledButtons: string[] = [];
    for (const btn of scopeRoot.querySelectorAll("button:disabled")) {
      if (!isVisible(btn)) continue;
      if (getComputedStyle(btn).pointerEvents === "none") {
        nonHitTestableDisabledButtons.push(describeNode(btn));
      }
    }

    // WCAG 2.1 AA text contrast via Chromium Canvas2D compositing (handles oklch, oklab, color-mix, alpha layers).
    const canvas = document.createElement("canvas");
    canvas.width = 1;
    canvas.height = 1;
    const ctx = canvas.getContext("2d", { willReadFrequently: true })!;

    const srgbChannel = (v: number): number => {
      const s = v / 255;
      return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    };
    const luminance = (r: number, g: number, b: number): number =>
      0.2126 * srgbChannel(r) + 0.7152 * srgbChannel(g) + 0.0722 * srgbChannel(b);
    const contrastRatio = (bg: [number, number, number], fg: [number, number, number]): number => {
      const l1 = luminance(bg[0], bg[1], bg[2]);
      const l2 = luminance(fg[0], fg[1], fg[2]);
      const lighter = Math.max(l1, l2);
      const darker = Math.min(l1, l2);
      return (lighter + 0.05) / (darker + 0.05);
    };

    const contrastViolations: string[] = [];
    const meaningfulChar = /[\p{L}\p{N}]/u;

    const walkTextElements = (root: Element) => {
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      const checkedElements = new Set<Element>();
      let textNode = walker.nextNode();
      while (textNode) {
        const raw = textNode.nodeValue?.trim() ?? "";
        const parent = textNode.parentElement;
        textNode = walker.nextNode();
        if (!raw || !meaningfulChar.test(raw) || !parent || checkedElements.has(parent)) continue;
        checkedElements.add(parent);

        if (!isVisible(parent) || isDisabledControl(parent)) continue;
        const st = getComputedStyle(parent);
        // Skip visually-hidden screen-reader-only helpers (1x1 clip rect).
        const rect = parent.getBoundingClientRect();
        if (rect.width <= 2 && rect.height <= 2 && st.overflow === "hidden") continue;

        // Collect ancestor chain from html -> ... -> parent to composite backgrounds accurately.
        const chain: Element[] = [];
        let cur: Element | null = parent;
        while (cur) {
          chain.push(cur);
          cur = cur.parentElement;
        }
        chain.reverse();

        ctx.globalAlpha = 1;
        ctx.fillStyle = currentTheme === "dark" ? "#09090b" : "#ffffff";
        ctx.fillRect(0, 0, 1, 1);

        let cumulativeOpacity = 1;
        for (const ancestor of chain) {
          const ast = getComputedStyle(ancestor);
          const op = Number(ast.opacity);
          if (Number.isFinite(op)) cumulativeOpacity *= op;
          if (ast.backgroundColor && ast.backgroundColor !== "rgba(0, 0, 0, 0)" && ast.backgroundColor !== "transparent") {
            ctx.globalAlpha = cumulativeOpacity;
            ctx.fillStyle = ast.backgroundColor;
            ctx.fillRect(0, 0, 1, 1);
          }
        }
        const bgData = ctx.getImageData(0, 0, 1, 1).data;
        const bg: [number, number, number] = [bgData[0]!, bgData[1]!, bgData[2]!];

        ctx.globalAlpha = cumulativeOpacity;
        ctx.fillStyle = st.color;
        ctx.fillRect(0, 0, 1, 1);
        const fgData = ctx.getImageData(0, 0, 1, 1).data;
        const fg: [number, number, number] = [fgData[0]!, fgData[1]!, fgData[2]!];

        const ratio = contrastRatio(bg, fg);
        const fontSize = parseFloat(st.fontSize);
        const fontWeight = Number(st.fontWeight) || (st.fontWeight === "bold" ? 700 : 400);
        const isLargeText = fontSize >= 24 || (fontSize >= 18.66 && fontWeight >= 700);
        const minRatio = isLargeText ? 3.0 : 4.5;

        // Allow 0.03 tolerance for 8-bit Canvas2D channel rounding.
        if (ratio + 0.03 < minRatio) {
          contrastViolations.push(
            `${describeNode(parent)}: contrast ${ratio.toFixed(2)}:1 < ${minRatio}:1 (fg=${st.color}, rgb=${fg.join(",")} on bg=${bg.join(",")})`,
          );
        }
      }
    };

    walkTextElements(scopeRoot);

    const horizontalOverflowPx = Math.max(0, document.documentElement.scrollWidth - window.innerWidth);

    return {
      theme: currentTheme,
      unlabeledControls,
      ariaHiddenFocusable,
      positiveTabIndex,
      nonHitTestableDisabledButtons,
      contrastViolations,
      horizontalOverflowPx,
    };
  }, theme);
}

export async function expectDualThemeA11y(page: Page, contextLabel: string) {
  for (const theme of ["light", "dark"] as const) {
    const report = await auditPageA11y(page, theme);
    expect(report, `${contextLabel} [${theme}]`).toEqual({
      theme,
      unlabeledControls: [],
      ariaHiddenFocusable: [],
      positiveTabIndex: [],
      nonHitTestableDisabledButtons: [],
      contrastViolations: [],
      horizontalOverflowPx: 0,
    });
  }
}
