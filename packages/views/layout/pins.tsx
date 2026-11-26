"use client";

import { ApiError, paths, pinsQueryOptions, useDeletePinMutation, useReorderPinsMutation } from "@baton/core";
import { Button, SortableList } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { sortLabels } from "../settings/settings-controls";
import { useWorkspace } from "./workspace-guard";

export function Pins() {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const query = useQuery(pinsQueryOptions(api, id));
  const reorder = useReorderPinsMutation(api, id);
  const unpin = useDeletePinMutation(api, id);
  const heading = useId();
  const pins = [...(query.data?.pins ?? [])].sort((a, b) => a.position - b.position);
  const visible = pins.flatMap(pin => {
    if (pin.itemType === "unknown") return [];
    const identifier = pin.itemType === "issue" ? pin.identifier : null;
    return [{
      ...pin, itemType: pin.itemType,
      label: identifier ? `${identifier} ${pin.title}` : pin.title,
      href: pin.itemType === "issue" ? paths.issue(slug, identifier ?? pin.itemId) : paths.project(slug, pin.itemId),
    }];
  });
  if (!query.isError && !visible.length) return null;

  const pending = reorder.isPending || unpin.isPending;
  const error = reorder.error ?? unpin.error;
  const message = error instanceof ApiError && error.code === "validation" && error.field === "ids"
    ? t("sidebarPinsChanged") : errorMessage(error);
  return (
    <section aria-labelledby={heading} className="mb-5">
      <h2 id={heading} className="mb-1 text-caption font-medium text-muted">{t("sidebarPins")}</h2>
      {query.isError ? (
        <div className="flex flex-wrap items-center gap-x-2 text-caption text-muted">
          <p>{t("sidebarPinsLoadFailed")}</p>
          <Button variant="ghost" loading={query.isFetching} className="min-h-7! px-2! py-0!"
            onClick={() => { void query.refetch(); }}>{t("retry")}</Button>
        </div>
      ) : <>
        <SortableList compact items={visible} labels={sortLabels} pending={pending}
          onReorder={ids => {
            unpin.reset();
            // The API requires every ID, including hidden item types.
            const remaining = ids.values();
            reorder.mutate(pins.map(pin => pin.itemType === "unknown" ? pin.id : (remaining.next().value ?? pin.id)));
          }}
          renderItem={pin => (
            <div className="flex min-w-0 items-center gap-1">
              <NavigationLink href={pin.href} title={pin.label} className="block min-w-0 flex-1 truncate text-caption">
                {pin.itemType === "project" && pin.icon && <span aria-hidden="true" className="mr-1">{pin.icon}</span>}
                {pin.label}
              </NavigationLink>
              <Button variant="ghost" className="min-h-7! min-w-7 px-0! py-0!" disabled={pending}
                aria-label={format(t("sidebarUnpin"), { title: pin.title })}
                onClick={() => {
                  reorder.reset();
                  unpin.mutate({ itemType: pin.itemType, itemId: pin.itemId });
                }}><span aria-hidden="true">×</span></Button>
            </div>
          )} />
        {error && <p role="alert" className="mt-2 text-caption text-warning-ink">{message}</p>}
      </>}
    </section>
  );
}
