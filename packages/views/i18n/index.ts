import { zh } from "./zh";

export function t(key: keyof typeof zh): string {
  return zh[key];
}
