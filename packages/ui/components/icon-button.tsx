import type { ComponentProps, ReactNode } from "react";
import { buttonBaseClassName, buttonVariantClassName } from "./button";

export type IconButtonVariant = "ghost" | "secondary";
export type IconButtonSize = "sm" | "md";

type IconButtonProps = Omit<ComponentProps<"button">, "aria-label" | "children"> & {
  /** Icon-only buttons have no visible text, so the accessible name is required. */
  "aria-label": string;
  variant?: IconButtonVariant;
  size?: IconButtonSize;
  children: ReactNode;
};

const sizeClassNames: Record<IconButtonSize, string> = {
  sm: "size-7 text-caption",
  md: "size-8 text-control",
};

/** A square button holding only an icon. */
export function IconButton({
  variant = "ghost", size = "md", type = "button", className = "", children, ...props
}: IconButtonProps) {
  return (
    <button {...props} type={type}
      className={`${buttonBaseClassName} ${sizeClassNames[size]} ${buttonVariantClassName(variant)} ${className}`}>
      {children}
    </button>
  );
}
