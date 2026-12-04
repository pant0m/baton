import type { IssueDetail, UpdateIssueInput } from "@baton/core";
import { PropertyChip, PropertyPicker, type PropertyOption } from "@baton/ui";
import { useState, type ComponentProps } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";

export type IssueSave = (input: UpdateIssueInput | ((current: IssueDetail) => UpdateIssueInput)) => Promise<unknown>;

export function useFieldSave(describeError = errorMessage) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  async function run(write: () => Promise<unknown>) {
    if (pending) return false;
    setError(undefined);
    setPending(true);
    try {
      await write();
      return true;
    } catch (cause) {
      setError(describeError(cause));
      return false;
    } finally {
      setPending(false);
    }
  }
  return { pending, error, setError, run };
}


type IssuePropertyProps = Omit<ComponentProps<typeof PropertyPicker>, "search">;

export function IssueProperty(props: IssuePropertyProps) {
  return <PropertyPicker {...props} search={{
    label: t("issuePropertySearch", { property: props.label }),
    empty: t("issuePropertyNoMatches"),
  }} />;
}

export function IssuePropertyChip(props: Omit<ComponentProps<typeof PropertyChip>, "search">) {
  return <PropertyChip {...props} search={{
    label: t("issuePropertySearch", { property: props.label }),
    empty: t("issuePropertyNoMatches"),
  }} />;
}

export function SavedIssueProperty({ value, display, options, onSave, ...props }: Omit<IssuePropertyProps,
  "value" | "onSelect" | "loading" | "error"> & {
  value: string;
  onSave: (value: string) => Promise<unknown>;
}) {
  const field = useFieldSave();
  const [selected, setSelected] = useState(value);
  const selectedOption = options.find(option => option.id === selected);
  return <IssueProperty {...props} options={options} value={field.pending ? selected : value}
    display={field.pending ? selectedOption?.label ?? display : display}
    error={field.error} loading={field.pending} onSelect={next => {
      if (next === value) return;
      setSelected(next);
      void field.run(() => onSave(next));
    }} />;
}

export type { PropertyOption };
