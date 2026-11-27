import { runtimesQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { Badge, StatusDot } from "@baton/ui";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";

const dateFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "medium" });

export function useRuntimes({ refetchInterval = 30_000 }: { refetchInterval?: number } = {}) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...runtimesQueryOptions(api, id), refetchInterval });
}

export function runtimeStatusLabel(online: boolean) {
  return t(online ? "runtimeOnline" : "runtimeOffline");
}

export function RuntimeStatus({ online }: { online: boolean }) {
  return (
    <Badge tone={online ? "success" : "neutral"}>
      <StatusDot tone={online ? "online" : "offline"} />
      {runtimeStatusLabel(online)}
    </Badge>
  );
}

export function RuntimeTimestamp({ value }: { value: string }) {
  return <time dateTime={value}>{dateFormat.format(new Date(value))}</time>;
}
