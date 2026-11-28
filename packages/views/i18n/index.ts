import { zh } from "./zh";

export { formatSquads, tSquads, zhSquads } from "./zh-squads";
export { tCollab, zhCollab } from "./zh-collab";
export { tChats, zhChats } from "./zh-chats";
export { formatViews, tViews, zhViews } from "./zh-views";

export function t(key: keyof typeof zh): string {
  return zh[key];
}

export function format(template: string, values: Readonly<Record<string, string | number>>): string {
  return template.replace(/\{(\w+)\}/gu, (placeholder: string, name: string) =>
    Object.hasOwn(values, name) ? String(values[name]) : placeholder);
}
