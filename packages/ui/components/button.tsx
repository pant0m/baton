import type { ComponentProps } from "react";

export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";
export type ButtonSize = "sm" | "md";

type ButtonProps = ComponentProps<"button"> & {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
};

const variantClassNames: Record<ButtonVariant, string> = {
  primary: "bg-action text-on-action shadow-xs enabled:hover:bg-action-hover",
  secondary: "border border-divider bg-surface text-ink shadow-xs enabled:hover:border-border-strong enabled:hover:bg-surface-subtle",
  danger: "border border-danger-ink/20 bg-danger-surface text-danger-ink enabled:hover:border-danger-ink/60",
  ghost: "bg-transparent text-muted enabled:hover:bg-surface-subtle enabled:hover:text-ink",
};

export function buttonVariantClassName(variant: ButtonVariant = "primary") {
  return variantClassNames[variant];
}

// Shared by Button and IconButton. Disabled buttons stay hit-testable (no pointer-events-none) so the
// not-allowed cursor shows and tooling can still inspect them.
export const buttonBaseClassName = "inline-flex shrink-0 cursor-pointer items-center justify-center rounded-control "
  + "transition-[background-color,border-color,color,box-shadow,transform,scale] duration-(--duration-micro) ease-(--ease-out-quart) "
  + "enabled:active:scale-[0.98] motion-reduce:transition-none "
  + "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50";

/**
 * Hides a secondary control until its `group` ancestor is hovered or holds focus. It stays focusable and named
 * for keyboards and screen readers, and stays visible where there is no hover, as on touch screens.
 */
export const hoverRevealClassName = "transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) motion-reduce:transition-none [@media(hover:hover)]:opacity-0 "
  + "group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100";

// min-height (not a fixed height) keeps multi-line labels and caller size overrides working.
const sizeClassNames: Record<ButtonSize, string> = {
  md: "min-h-8 px-3 py-1 text-control",
  sm: "min-h-7 px-2.5 py-0.5 text-caption",
};

export function buttonClassName({ variant = "primary", size = "md" }: Pick<ButtonProps, "variant" | "size"> = {}) {
  return `${buttonBaseClassName} gap-1.5 font-medium leading-5 ${sizeClassNames[size]} ${variantClassNames[variant]}`;
}

export function Button({
  variant = "primary", size = "md", loading = false, disabled, type = "button", className = "", children, ...props
}: ButtonProps) {
  return (
    <button {...props} type={type} disabled={disabled || loading} aria-busy={loading || undefined}
      className={`${buttonClassName({ variant, size })} ${className}`}>
      {loading && <span aria-hidden="true" className="size-3 animate-spin rounded-spinner border-2 border-current border-r-transparent motion-reduce:animate-none" />}
      {children}
    </button>
  );
}
