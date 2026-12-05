import { useMemberDirectory } from "@baton/core";
import { Avatar, Checkbox, Input } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "./load-feedback";

export function SharedMemberPicker({ workspaceId, ownerId, selected, onChange, disabled }: {
  workspaceId: string;
  ownerId: string;
  selected: readonly string[];
  onChange: (ids: string[]) => void;
  disabled?: boolean;
}) {
  const api = useApi();
  const [search, setSearch] = useState("");
  const { matching: membersQuery } = useMemberDirectory(api, workspaceId, search, "members");
  const needle = search.trim().toLocaleLowerCase();
  const shown = (membersQuery.data?.members ?? []).filter(member =>
    member.userId !== ownerId && member.role !== "guest" && (
      member.name.toLocaleLowerCase().includes(needle) || member.email.toLocaleLowerCase().includes(needle)));
  return (
    <fieldset className="grid min-w-0 gap-2">
      <legend className="sr-only">{t("runtimeSharingMembers")}</legend>
      <Input
        type="search"
        aria-label={t("runtimeSharingSearch")}
        placeholder={t("runtimeSharingSearch")}
        value={search}
        onChange={event => setSearch(event.currentTarget.value)}
      />
      <LoadFeedback queries={[membersQuery]} />
      {membersQuery.data && (shown.length ? (
        <ul className="grid divide-y divide-divider rounded-control border border-divider">
          {shown.map(member => (
            <li key={member.userId}>
              <label className="flex min-w-0 cursor-pointer items-center gap-2 px-3 py-2 hover:bg-surface-subtle">
                <Checkbox
                  checked={selected.includes(member.userId)}
                  disabled={disabled}
                  onChange={event => onChange(event.currentTarget.checked
                      ? [...selected, member.userId].sort() : selected.filter(id => id !== member.userId))}
                />
                <Avatar kind="member" size="xs" name={member.name} avatar={member.avatar} seed={member.userId} />
                <span className="min-w-0 truncate font-medium">{member.name}</span>
                <span className="min-w-0 truncate text-caption text-muted">{member.email}</span>
              </label>
            </li>
          ))}
        </ul>
      ) : <p className="text-caption text-muted">{t("runtimeSharingNoMembers")}</p>)}
    </fieldset>
  );
}
