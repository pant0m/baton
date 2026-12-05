import { readIssuePropertyValue, type Agent, type IssueProperty, type Member } from "@baton/core";
import { formatCalendarDate, t } from "../i18n";
import { actorLabel } from "./issue-display";

export type IssuePropertyDirectory = {
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
};

/**
 * One-line text for the value an issue holds for property, or undefined when it holds none. A value that does not
 * fit the property's kind, as a newer server could store, is shown as its JSON.
 */
export function issuePropertyDisplay(property: IssueProperty, raw: unknown, directory: IssuePropertyDirectory) {
  if (raw === undefined || raw === null) return undefined;
  const read = readIssuePropertyValue(property, raw);
  if (!read) return JSON.stringify(raw);
  const actor = (value: { type: "member" | "agent"; id: string }) =>
    actorLabel(value, directory.members, directory.membersTruncated, directory.agents);
  const option = (value: string) => property.options.includes(value) ? value : t("issuePropertyRemovedOption", { value });
  switch (read.kind) {
    case "text":
    case "url":
      return read.value;
    case "number":
      return String(read.value);
    case "date":
      return formatCalendarDate(read.value);
    case "checkbox":
      return t(read.value ? "issuePropertyChecked" : "issuePropertyUnchecked");
    case "select":
      return option(read.value);
    case "multi_select":
      return read.value.map(option).join(", ");
    case "actor":
      return actor(read.value);
    case "multi_actor":
      return read.value.map(actor).join(", ");
  }
}
