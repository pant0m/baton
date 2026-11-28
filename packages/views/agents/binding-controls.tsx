import { Button, Checkbox, Field, Select } from "@baton/ui";
import { useState } from "react";
import { format, t } from "../i18n";

export function BindingPicker({ options, label, emptyLabel, pending, onBind }: {
  options: readonly { id: string; name: string }[];
  label: string;
  emptyLabel: string;
  pending: boolean;
  onBind: (id: string, success: () => void) => void;
}) {
  const [selected, setSelected] = useState("");
  const value = options.some(item => item.id === selected) ? selected : "";
  if (!options.length) return <p className="text-caption text-muted">{emptyLabel}</p>;
  return (
    <form className="flex flex-wrap items-end gap-2" onSubmit={event => {
      event.preventDefault();
      if (value && !pending) onBind(value, () => setSelected(""));
    }}>
      <Field label={label}>
        {control => <Select {...control} value={value} disabled={pending} onChange={event => setSelected(event.target.value)}>
          <option value="">{t("bindingSelect")}</option>
          {options.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}
        </Select>}
      </Field>
      <Button type="submit" loading={pending} disabled={!value}>{label}</Button>
    </form>
  );
}

export function BindingControls({ name, enabled, pending, onToggle, onRemove }: {
  name: string;
  enabled: boolean;
  pending: boolean;
  onToggle?: (enabled: boolean) => void;
  onRemove?: () => void;
}) {
  const status = t(enabled ? "bindingEnabled" : "bindingDisabled");
  return (
    <div className="flex flex-wrap items-center gap-2">
      {onToggle ? <label className="flex min-h-10 items-center gap-2">
        <Checkbox role="switch" aria-label={format(t("bindingToggleNamed"), { name })} checked={enabled} disabled={pending}
          onChange={event => onToggle(event.target.checked)} />
        <span className="text-caption text-muted">{status}</span>
      </label> : <span className="text-caption text-muted">{status}</span>}
      {onRemove && <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" disabled={pending} aria-label={format(t("bindingRemoveNamed"), { name })}
        onClick={onRemove}>{t("bindingRemove")}</Button>}
    </div>
  );
}
