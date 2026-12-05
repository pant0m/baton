import { issuePropertiesQueryOptions, type IssueProperty } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

export function useWorkspaceIssueProperties(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...issuePropertiesQueryOptions(api, id), enabled });
}

const kindLabels: Record<IssueProperty["kind"], MessageKey> = {
  text: "issuePropertyKindText",
  number: "issuePropertyKindNumber",
  select: "issuePropertyKindSelect",
  multi_select: "issuePropertyKindMultiSelect",
  date: "issuePropertyKindDate",
  checkbox: "issuePropertyKindCheckbox",
  url: "issuePropertyKindUrl",
  actor: "issuePropertyKindActor",
  multi_actor: "issuePropertyKindMultiActor",
  unknown: "issuePropertyKindUnknown",
};

export function issuePropertyKindLabel(kind: IssueProperty["kind"]) {
  return t(kindLabels[kind]);
}

export function issuePropertyName(property: Pick<IssueProperty, "name" | "archivedAt">) {
  return property.archivedAt ? t("issuePropertyArchivedName", { name: property.name }) : property.name;
}
