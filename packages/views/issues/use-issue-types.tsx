"use client";

import { issueTypesQueryOptions, type IssueType, type IssueTypeField } from "@baton/core";
import { ColorSwatch, Field, Input, Select, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import type { ChangeEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

export function useWorkspaceIssueTypes(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...issueTypesQueryOptions(api, id), enabled });
}

export function CustomFieldControl({
  field,
  value,
  onChange,
  onBlur,
  saving = false,
  disabled = false,
  required,
  error,
}: {
  field: IssueTypeField;
  value: string;
  onChange: (value: string) => void;
  onBlur?: () => void;
  saving?: boolean;
  disabled?: boolean;
  required?: boolean;
  error?: string;
}) {
  return (
    <Field label={field.name} error={error} hint={saving ? t("saving") : undefined}>
      {props => {
        const control = {
          ...props,
          value,
          disabled: saving || disabled,
          required,
          onChange: (event: ChangeEvent<HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement>) =>
            onChange(event.target.value),
        };
        if (field.kind === "select") {
          return (
            <Select {...control}>
              <option value="">{field.placeholder || t("issueTypeFieldUnset")}</option>
              {value && !field.options.includes(value) && <option value={value} disabled>{value}</option>}
              {field.options.map(option => <option key={option} value={option}>{option}</option>)}
            </Select>
          );
        }
        if (field.kind === "textarea") {
          return <Textarea {...control} placeholder={field.placeholder} rows={3} onBlur={onBlur} />;
        }
        return <Input {...control} placeholder={field.placeholder} onBlur={onBlur} />;
      }}
    </Field>
  );
}

export function IssueTypeBadge({
  typeKey,
  issueTypes,
}: {
  typeKey: string | undefined;
  issueTypes?: readonly IssueType[];
}) {
  const effectiveKey = typeKey ?? "task";
  if (effectiveKey === "task") return null;
  const found = issueTypes?.find(item => item.key === effectiveKey);
  const label = found?.name ?? effectiveKey;
  const color = found?.color ?? "#64748b";

  return (
    <span
      data-issue-type={effectiveKey}
      className="inline-flex shrink-0 items-center gap-1 rounded-full border border-divider bg-surface-subtle px-2 py-0.5 text-[11px] leading-4 font-medium text-ink"
    >
      <ColorSwatch color={color} className="size-1.5! border-0!" />
      <span>{label}</span>
    </span>
  );
}
