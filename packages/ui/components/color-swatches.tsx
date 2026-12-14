import { useId, type ComponentProps } from "react";

export const swatchColors = [
  "#667484", "#986554", "#B74453", "#C16632", "#A27B16", "#657C27",
  "#2D8059", "#237C7D", "#3077A7", "#4B62A8", "#8154A8", "#A25082",
] as const;

export function ColorSwatch({ color, className = "" }: { color: string; className?: string }) {
  return <span aria-hidden="true" className={`inline-block size-4 shrink-0 rounded-full border border-divider ${className}`}
    style={{ backgroundColor: color }} />;
}

export function ColorSwatchPicker({ label, value, colorName, onChange, disabled, ...props }: {
  label: string;
  value: string;
  colorName: (color: string) => string;
  onChange: (color: string) => void;
} & Pick<ComponentProps<"fieldset">, "disabled" | "aria-describedby" | "aria-invalid">) {
  const name = useId();
  return (
    <fieldset {...props} disabled={disabled} className="grid gap-2">
      <legend className="font-medium">{label}</legend>
      <div className="flex flex-wrap gap-2">
        {swatchColors.map(color => (
          <label key={color} className="relative block">
            <input type="radio" className="peer sr-only" name={name} aria-label={colorName(color)} value={color}
              checked={value === color} onChange={() => onChange(color)} />
            <ColorSwatch color={color} className="size-8 cursor-pointer transition-transform duration-(--duration-micro) ease-(--ease-out-quart) motion-reduce:transition-none
              hover:scale-105 peer-active:scale-95 peer-checked:ring-2 peer-checked:ring-action
              peer-checked:ring-offset-2 peer-focus-visible:outline-2 peer-focus-visible:outline-offset-4 peer-focus-visible:outline-action
              peer-disabled:cursor-default peer-disabled:opacity-60 peer-disabled:hover:scale-100" />
          </label>
        ))}
      </div>
      <div className="flex items-center gap-2">
        <ColorSwatch color={value} />
        <output aria-label={colorName(value)} className="font-mono text-caption tabular-nums text-muted">{value}</output>
      </div>
    </fieldset>
  );
}
