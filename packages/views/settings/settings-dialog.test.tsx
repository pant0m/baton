import { paths } from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { me, setup, workspace } from "../test-support";
import { settingsViewOf, SettingsDialogProvider } from "./settings-dialog";
import "./settings-test-support";

const slug = workspace.slug;
const board = paths.issues(slug);

function Page() {
  const { push, pathname } = useNavigation();
  return <>
    <NavigationLink href={paths.settings(slug)}>open settings</NavigationLink>
    <button type="button" onClick={() => push(paths.settingsTokens(slug))}>open tokens</button>
    <button type="button" onClick={() => push(board)}>go to board</button>
    <p>page at {pathname}</p>
  </>;
}

function mount(pathname: string, children: ReactNode = <Page />) {
  return setup(
    <AuthGuard><WorkspaceGuard slug={slug}><SettingsDialogProvider>{children}</SettingsDialogProvider></WorkspaceGuard></AuthGuard>,
    { cachedMe: me, navigation: { pathname } },
  );
}

const dialog = () => screen.getByRole("dialog", { name: t("settings") });
const sidebar = () => within(within(dialog()).getByRole("complementary"));
const sectionLink = (name: string) => sidebar().getByRole("link", { name });
const advancedToggle = () => sidebar().getByRole("button", { name: "高级与自动化" });
const linkLabels = () => sidebar().queryAllByRole("link").map(link => link.textContent);

test("a settings link opens a dialog over the current page instead of navigating", async () => {
  const { navigation } = mount(board);
  fireEvent.click(await screen.findByRole("link", { name: "open settings" }));

  expect(sectionLink(t("settingsGeneral")).getAttribute("aria-current")).toBe("page");
  expect(await within(dialog()).findByRole("heading", { name: t("settingsGeneral"), level: 1 })).toBeTruthy();
  // The page underneath stays where it was.
  expect(screen.getByText(`page at ${board}`)).toBeTruthy();
  expect(navigation.push).not.toHaveBeenCalled();
  expect(navigation.replace).not.toHaveBeenCalled();
});

test("the sidebar discloses advanced settings on demand", async () => {
  mount(board);
  fireEvent.click(await screen.findByRole("link", { name: "open settings" }));

  const core = [
    t("settingsGeneral"), t("settingsProfile"), t("appearance"), t("settingsNotifications"),
    t("statuses"), t("workflows"), t("mcpSettings"), t("settingsCode"), t("settingsNavMembers"), t("usage"),
  ];
  const advanced = [
    t("labels"), t("issueTypeCfgNav"), t("issuePropertiesNav"), t("settingsPlugins"), t("settingsQuickActions"),
    t("settingsAutopilots"), t("settingsWebhooks"), t("tokens"), t("settingsSecurity"),
  ];
  expect(advancedToggle().getAttribute("aria-expanded")).toBe("false");
  expect(linkLabels()).toEqual(core);
  fireEvent.click(advancedToggle());
  expect(advancedToggle().getAttribute("aria-expanded")).toBe("true");
  expect(linkLabels()).toEqual([...core, ...advanced]);
  fireEvent.click(advancedToggle());
  expect(linkLabels()).toEqual(core);
});

test("search filters both tiers by label or keyword and restores the sidebar when cleared", async () => {
  mount(board);
  fireEvent.click(await screen.findByRole("link", { name: "open settings" }));
  const search = sidebar().getByRole("searchbox", { name: "筛选设置…" });
  search.focus();
  const filter = (value: string) => fireEvent.change(search, { target: { value } });

  filter("常规");
  expect(linkLabels()).toEqual([t("settingsGeneral")]);
  filter("WEBhook");
  expect(linkLabels()).toEqual([t("settingsAutopilots"), t("settingsWebhooks")]);
  expect(advancedToggle().getAttribute("aria-expanded")).toBe("true");
  filter(" kms ");
  expect(linkLabels()).toEqual([t("settingsSecurity")]);
  filter("no such setting");
  expect(linkLabels()).toEqual([]);
  expect(sidebar().getByRole("status").textContent).toBe("未找到匹配的设置项");
  expect(document.activeElement).toBe(search);
  filter("");
  expect(advancedToggle().getAttribute("aria-expanded")).toBe("false");
  expect(sectionLink(t("settingsGeneral")).getAttribute("aria-current")).toBe("page");

  filter("kms");
  fireEvent.click(sectionLink(t("settingsSecurity")));
  expect(search).toHaveProperty("value", "");
  expect(advancedToggle().getAttribute("aria-expanded")).toBe("true");
  expect(document.activeElement).toBe(sectionLink(t("settingsSecurity")));
});

test("sections switch inside the dialog, and the close button and Escape dismiss it", async () => {
  const { navigation } = mount(board);
  fireEvent.click(await screen.findByRole("button", { name: "open tokens" }));
  expect(await within(dialog()).findByRole("heading", { level: 1, name: t("tokens") })).toBeTruthy();
  expect(advancedToggle().getAttribute("aria-expanded")).toBe("true");
  expect(document.activeElement).toBe(sectionLink(t("tokens")));

  fireEvent.click(sectionLink(t("appearance")));
  expect(await within(dialog()).findByRole("heading", { level: 1, name: t("appearance") })).toBeTruthy();
  expect(sectionLink(t("appearance")).getAttribute("aria-current")).toBe("page");
  expect(advancedToggle().getAttribute("aria-expanded")).toBe("false");
  expect(navigation.push).not.toHaveBeenCalled();

  fireEvent.click(within(dialog()).getByRole("button", { name: t("settingsClose") }));
  expect(screen.queryByRole("dialog")).toBeNull();

  // Reopening starts from the default section again.
  fireEvent.click(screen.getByRole("link", { name: "open settings" }));
  expect(sectionLink(t("settingsGeneral")).getAttribute("aria-current")).toBe("page");
  fireEvent(dialog(), new Event("cancel", { cancelable: true }));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("navigating elsewhere closes the dialog and performs the real navigation", async () => {
  const { navigation } = mount(paths.projects(slug));
  fireEvent.click(await screen.findByRole("link", { name: "open settings" }));
  expect(dialog()).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "go to board" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(navigation.push).toHaveBeenCalledExactlyOnceWith(board);
});

test("a settings URL shows the dialog for that section, keeps the URL in step, and closes to the board", async () => {
  const { navigation } = mount(paths.settingsTokens(slug));
  expect(await within(dialog()).findByRole("heading", { level: 1, name: t("tokens") })).toBeTruthy();
  expect(sectionLink(t("tokens")).getAttribute("aria-current")).toBe("page");
  expect(document.activeElement).toBe(sectionLink(t("tokens")));

  fireEvent.click(sectionLink(t("appearance")));
  expect(navigation.push).toHaveBeenCalledExactlyOnceWith(paths.settingsAppearance(slug));

  fireEvent.click(within(dialog()).getByRole("button", { name: t("settingsClose") }));
  expect(navigation.replace).toHaveBeenCalledExactlyOnceWith(board);
});

test("settings paths resolve to their views", () => {
  const root = paths.settings(slug);
  expect(settingsViewOf(slug, root)).toEqual({ section: "general" });
  expect(settingsViewOf(slug, `${root}/`)).toEqual({ section: "general" });
  expect(settingsViewOf(slug, paths.settingsGeneral(slug))).toEqual({ section: "general" });
  expect(settingsViewOf(slug, paths.settingsMembers(slug))).toEqual({ section: "members" });
  expect(settingsViewOf(slug, paths.settingsStatuses(slug))).toEqual({ section: "statuses" });
  expect(settingsViewOf(slug, paths.settingsIssueTypes(slug))).toEqual({ section: "issueTypes" });
  expect(settingsViewOf(slug, paths.settingsCode(slug))).toEqual({ section: "code" });
  expect(settingsViewOf(slug, paths.settingsNotifications(slug))).toEqual({ section: "notifications" });
  expect(settingsViewOf(slug, paths.mcpSettings(slug))).toEqual({ section: "mcpSettings" });
  expect(settingsViewOf(slug, paths.settingsPlugins(slug))).toEqual({ section: "plugins" });
  expect(settingsViewOf(slug, paths.settingsQuickActions(slug))).toEqual({ section: "quickActions" });
  expect(settingsViewOf(slug, paths.settingsAutopilots(slug))).toEqual({ section: "autopilots" });
  expect(settingsViewOf(slug, paths.settingsWebhooks(slug))).toEqual({ section: "webhooks" });
  expect(settingsViewOf(slug, paths.settingsWorkflows(slug))).toEqual({ section: "workflows" });
  expect(settingsViewOf(slug, paths.settingsWorkflowNew(slug))).toEqual({ section: "workflows", workflow: "new" });
  expect(settingsViewOf(slug, paths.settingsWorkflow(slug, "a b"))).toEqual({ section: "workflows", workflow: { id: "a b" } });
  expect(settingsViewOf(slug, `${root}/nope`)).toEqual({ section: "general" });
  expect(settingsViewOf(slug, `${root}/tokens/extra`)).toEqual({ section: "general" });
  expect(settingsViewOf(slug, board)).toBeUndefined();
});

test("narrow viewports scroll the active mobile settings tab into view and focus the content region", async () => {
  vi.stubGlobal("matchMedia", () => Object.assign(new EventTarget(), { matches: false }));
  const scrolled: { element: HTMLElement; arg: unknown }[] = [];
  const original = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "scrollIntoView");
  HTMLElement.prototype.scrollIntoView = function (this: HTMLElement, arg?: unknown) {
    scrolled.push({ element: this, arg });
  };
  try {
    mount(paths.settingsAppearance(slug));
    const region = await within(dialog()).findByRole("region", { name: t("appearance") });
    expect(document.activeElement).toBe(region);
    const mobileTabs = within(dialog()).getAllByRole("navigation", { name: t("settingsNav") })[1]!;
    expect(within(mobileTabs).getAllByRole("link")).toHaveLength(19);
    expect(within(mobileTabs).getByRole("link", { name: t("tokens") }).getAttribute("href")).toBe(paths.settingsTokens(slug));
    const activeTab = within(mobileTabs).getByRole("link", { name: t("appearance") });
    expect(scrolled).toContainEqual({ element: activeTab, arg: { block: "nearest", inline: "nearest" } });
  } finally {
    vi.unstubAllGlobals();
    if (original) Object.defineProperty(HTMLElement.prototype, "scrollIntoView", original);
    else delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  }
});
