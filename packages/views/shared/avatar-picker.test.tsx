import { Avatar } from "@baton/ui";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AvatarPicker } from "./avatar-picker";

afterEach(cleanup);

test("Chief of Staff avatar defaults to preset:chief-fox with an inline SVG", () => {
  const { container } = render(<Avatar name="领航助手" kind="agent" isChiefOfStaff />);
  const root = container.querySelector("[data-avatar-source]");
  expect(root?.getAttribute("data-avatar-source")).toBe("preset");
  expect(root?.getAttribute("data-avatar-preset")).toBe("preset:chief-fox");
  expect(root?.querySelector("svg")).toBeTruthy();
  expect(root?.querySelector("img")).toBeNull();
});

test.each([
  ["后端 API 助手", "preset:animal-otter"],
  ["前端工程师", "preset:animal-cat"],
  ["测试审查员", "preset:animal-shiba"],
  ["运维工程师", "preset:animal-capybara"],
] as const)("regular agent %s resolves role-matched cute animal preset %s", (name, expectedPreset) => {
  const { container } = render(<Avatar name={name} kind="agent" />);
  const root = container.querySelector("[data-avatar-source]");
  expect(root?.getAttribute("data-avatar-source")).toBe("preset");
  expect(root?.getAttribute("data-avatar-preset")).toBe(expectedPreset);
  expect(root?.querySelector("svg")).toBeTruthy();
  expect(root?.querySelector("img")).toBeNull();
});

test("member avatar renders a deterministic cute animal SVG preset instead of bare initials", () => {
  const first = render(<Avatar kind="member" name="Alice" seed="alice-1" />);
  const firstRoot = first.container.querySelector("[data-avatar-source]");
  const preset = firstRoot?.getAttribute("data-avatar-preset");
  expect(firstRoot?.getAttribute("data-avatar-source")).toBe("preset");
  expect(preset).toMatch(/^preset:animal-/u);
  expect(firstRoot?.querySelector("svg")).toBeTruthy();
  expect(firstRoot?.querySelector("img")).toBeNull();
  expect(firstRoot?.textContent).toBe("");

  const second = render(<Avatar kind="member" name="Alice" seed="alice-1" />);
  const secondRoot = second.container.querySelector("[data-avatar-source]");
  expect(secondRoot?.getAttribute("data-avatar-preset")).toBe(preset);
});

test("explicit pixel preset renders its pixel animal SVG", () => {
  const { container } = render(<Avatar name="Pixel Buddy" kind="agent" avatar="preset:pixel-panda" />);
  const root = container.querySelector("[data-avatar-source]");
  expect(root?.getAttribute("data-avatar-source")).toBe("preset");
  expect(root?.getAttribute("data-avatar-preset")).toBe("preset:pixel-panda");
  expect(root?.querySelector("svg rect")).toBeTruthy();
  expect(root?.querySelector("img")).toBeNull();
});

test("valid custom PNG data URL renders a custom img avatar", () => {
  const dataUrl = "data:image/png;base64,iVBORw0KGgo=";
  const { container } = render(<Avatar name="Alice" kind="member" avatar={dataUrl} />);
  const root = container.querySelector("[data-avatar-source]");
  expect(root?.getAttribute("data-avatar-source")).toBe("custom");
  const img = root?.querySelector("img");
  expect(img?.getAttribute("src")).toBe(dataUrl);
  expect(root?.querySelector("svg")).toBeNull();
});

test.each([
  "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=",
  "https://evil.test/x.png",
])("unsafe avatar URL %s is rejected and falls back to a cute animal SVG preset", (unsafeUrl) => {
  const { container } = render(<Avatar name="Alice" kind="member" seed="alice-1" avatar={unsafeUrl} />);
  const root = container.querySelector("[data-avatar-source]");
  expect(root?.getAttribute("data-avatar-source")).toBe("preset");
  expect(root?.getAttribute("data-avatar-preset")).toMatch(/^preset:animal-/u);
  expect(root?.querySelector("svg")).toBeTruthy();
  expect(root?.querySelector("img")).toBeNull();
});

test("AvatarPicker renders flat presets by default, switches to pixel presets, and calls onChange", () => {
  const onChange = vi.fn<(nextAvatar: string) => void>();
  render(<AvatarPicker kind="agent" value="" name="Helper" onChange={onChange} />);

  const flatTab = screen.getByRole("button", { name: t("avatarStyleFlat") });
  const pixelTab = screen.getByRole("button", { name: t("avatarStylePixel") });
  expect(flatTab.getAttribute("aria-pressed")).toBe("true");
  expect(pixelTab.getAttribute("aria-pressed")).toBe("false");
  expect(pixelTab.textContent).toBe("像素萌宠");

  const capybaraButton = screen.getByRole("button", { name: t("avatarPresetAnimalCapybara") });
  expect(screen.queryByRole("button", { name: t("avatarPresetPixelPanda") })).toBeNull();

  fireEvent.click(capybaraButton);
  expect(onChange).toHaveBeenCalledWith("preset:animal-capybara");

  fireEvent.click(pixelTab);
  expect(pixelTab.getAttribute("aria-pressed")).toBe("true");
  expect(flatTab.getAttribute("aria-pressed")).toBe("false");
  expect(screen.queryByRole("button", { name: t("avatarPresetAnimalCapybara") })).toBeNull();

  const pixelPanda = screen.getByRole("button", { name: t("avatarPresetPixelPanda") });
  const pixelFox = screen.getByRole("button", { name: t("avatarPresetPixelFox") });
  expect(pixelPanda.textContent).toBe("像素熊猫");
  expect(pixelFox.textContent).toBe("像素小狐");

  fireEvent.click(pixelPanda);
  expect(onChange).toHaveBeenCalledWith("preset:pixel-panda");
});

test("AvatarPicker shows the reset button only when value is non-empty and resets to empty string", () => {
  const onChange = vi.fn<(nextAvatar: string) => void>();
  const { rerender } = render(<AvatarPicker kind="member" value="" name="Alice" onChange={onChange} />);
  expect(screen.queryByRole("button", { name: t("avatarResetDefault") })).toBeNull();

  rerender(<AvatarPicker kind="member" value="preset:animal-capybara" name="Alice" onChange={onChange} />);
  const resetButton = screen.getByRole("button", { name: t("avatarResetDefault") });
  expect(resetButton.textContent).toBe("恢复默认");

  fireEvent.click(resetButton);
  expect(onChange).toHaveBeenCalledWith("");
});

test("AvatarPicker rejects unsupported upload file types with a localized alert", async () => {
  const onChange = vi.fn<(nextAvatar: string) => void>();
  const { container } = render(<AvatarPicker kind="member" value="" name="Alice" onChange={onChange} />);
  const fileInput = container.querySelector<HTMLInputElement>('input[type="file"]');
  expect(fileInput).toBeTruthy();

  const svgFile = new File(["<svg xmlns='http://www.w3.org/2000/svg'></svg>"], "evil.svg", {
    type: "image/svg+xml",
  });
  fireEvent.change(fileInput!, { target: { files: [svgFile] } });

  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe(t("avatarUploadUnsupported"));
  expect(onChange).not.toHaveBeenCalled();
});

test("AvatarPicker names its hidden file input and keeps it out of the tab order behind the upload button", () => {
  const { container } = render(<AvatarPicker kind="agent" value="" name="Atlas" onChange={() => {}} />);
  const fileInput = container.querySelector<HTMLInputElement>('input[type="file"]');
  expect(fileInput?.getAttribute("aria-label")).toBe(t("avatarUpload"));
  expect(fileInput?.tabIndex).toBe(-1);
  expect(screen.getByRole("button", { name: t("avatarUpload") })).toBeTruthy();
});
