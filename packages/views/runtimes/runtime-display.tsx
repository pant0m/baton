import { Badge } from "@baton/ui";
import { t } from "../i18n";

const dateFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "medium" });

export function runtimeStatusLabel(online: boolean) {
  return t(online ? "runtimeOnline" : "runtimeOffline");
}

export function RuntimeStatus({ online }: { online: boolean }) {
  return <Badge>{runtimeStatusLabel(online)}</Badge>;
}

export function RuntimeTimestamp({ value }: { value: string }) {
  return <time dateTime={value}>{dateFormat.format(new Date(value))}</time>;
}
