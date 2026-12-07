import { buildComboboxRows, type ComboboxGroup } from "@baton/ui";
import { expect, test } from "vitest";

const pinned = [{ value: "", label: "Runtime default" }];
const groups: ComboboxGroup[] = [
  { label: "anthropic", options: [{ value: "anthropic/opus", label: "Claude Opus", description: "anthropic/opus" }] },
  { label: "openai", options: [{ value: "openai/gpt", label: "GPT", description: "openai/gpt" }] },
  { options: [{ value: "local", label: "local" }] },
];

test.each([
  ["", ["", "anthropic/opus", "openai/gpt", "local"], undefined],
  ["OPUS", ["", "anthropic/opus"], "custom"],
  ["openai", ["", "openai/gpt"], "custom"],
  ["  gpt  ", ["", "openai/gpt"], undefined],
  ["Claude Opus", ["", "anthropic/opus"], undefined],
  ["runtime default", [""], undefined],
  [" my/model ", [""], "my/model"],
])("query %j keeps pinned rows, filters groups and offers a custom row only without an exact match", (query, values, custom) => {
  const rows = buildComboboxRows({ query, pinned, groups, allowCustom: true });
  expect(rows.flat.filter(row => row.kind !== "custom").map(row => row.option.value)).toEqual(values);
  expect(rows.custom?.option.value).toBe(custom === "custom" ? query.trim() : custom);
  expect(rows.flat.slice(values.length)).toEqual(rows.custom ? [rows.custom] : []);
});

test("drops empty groups, reports whether any suggestion exists, and offers no custom row unless allowed", () => {
  expect(buildComboboxRows({ query: "gpt", groups }).groups.map(group => group.label)).toEqual(["openai"]);
  expect(buildComboboxRows({ query: "unknown", groups }).custom).toBeUndefined();
  expect(buildComboboxRows({ query: "", pinned, groups: [] }).hasOptions).toBe(false);
  expect(buildComboboxRows({ query: "none", groups }).hasOptions).toBe(true);
});

test("a disabled suggestion is listed and filtered but never reached by the keyboard or kept as custom text", () => {
  const withDisabled: ComboboxGroup[] = [
    ...groups,
    { label: "Not available", options: [{ value: "fable", label: "Fable", description: "Needs a newer CLI", disabled: true }] },
  ];
  const rows = buildComboboxRows({ query: "", pinned, groups: withDisabled, allowCustom: true });
  expect(rows.groups.at(-1)?.rows.map(row => row.option.value)).toEqual(["fable"]);
  expect(rows.flat.map(row => row.option.value)).not.toContain("fable");
  const typed = buildComboboxRows({ query: "fable", pinned, groups: withDisabled, allowCustom: true });
  expect(typed.groups.map(group => group.label)).toEqual(["Not available"]);
  expect(typed.custom?.option.value).toBe("fable");
});
