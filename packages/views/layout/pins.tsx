"use client";

import { ApiError, paths, pinsQueryOptions, useDeletePinMutation, useReorderPinsMutation } from "@baton/core";
import { Button, IconButton, SortableList } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useLayoutEffect, useRef, type RefObject } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { sortLabels } from "../settings/settings-controls";
import { useWorkspace } from "../platform/workspace-guard";

export function Pins({ followingLink }: { followingLink: RefObject<HTMLAnchorElement | null> }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const query = useQuery(pinsQueryOptions(api, id));
  const reorder = useReorderPinsMutation(api, id);
  const unpin = useDeletePinMutation(api, id);
  const heading = useId();
  const section = useRef<HTMLElement>(null);
  const unpinFocus = useRef<{ button: HTMLButtonElement; neighbours: string[] } | null>(null);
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
  useLayoutEffect(() => {
    const request = unpinFocus.current;
    if (!request) return;
    if (unpin.isError) {
      unpinFocus.current = null;
      return;
    }
    if (request.button.isConnected) return;
    unpinFocus.current = null;
    const document = request.button.ownerDocument;
    if (document.activeElement !== document.body) return;
    const neighbour = request.neighbours.map(pinId => section.current?.querySelector<HTMLButtonElement>(
      `[data-unpin-id="${CSS.escape(pinId)}"]`,
    )).find(Boolean);
    (neighbour ?? followingLink.current)?.focus();
  });

  if (!query.isError && !visible.length) return null;

  const pending = reorder.isPending || unpin.isPending;
  const error = reorder.error ?? unpin.error;
  const message = error instanceof ApiError && error.code === "validation" && error.field === "ids"
    ? t("sidebarPinsChanged") : errorMessage(error);
  return (
    <section ref={section} aria-labelledby={heading} className="mb-5">
      <h2 id={heading} className="mb-1 px-2.5 text-dense font-medium tracking-wider text-muted/80 uppercase">{t("sidebarPins")}</h2>
      {visible.length > 0 && <>
        <SortableList compact items={visible} labels={sortLabels} pending={pending}
          onReorder={ids => {
            unpin.reset();
            // The API requires every ID, including hidden item types.
            const remaining = ids.values();
            reorder.mutate(pins.map(pin => pin.itemType === "unknown" ? pin.id : (remaining.next().value ?? pin.id)));
          }}
          renderItem={pin => (
            <div className="group/pin flex min-w-0 items-center gap-0.5">
              <NavigationLink href={pin.href} title={pin.label} variant="nav" className="min-w-0 flex-1 truncate py-1! text-control! font-normal!">
                {pin.itemType === "project" && pin.icon && <span aria-hidden="true" className="mr-1">{pin.icon}</span>}
                {pin.label}
              </NavigationLink>
              <IconButton size="sm" className="size-6! opacity-60 group-hover/pin:opacity-100 focus-visible:opacity-100 aria-disabled:cursor-not-allowed! aria-disabled:opacity-40!"
                aria-disabled={pending} data-unpin-id={pin.id} aria-label={t("sidebarUnpin", { title: pin.title })}
                onBlur={event => {
                  if (event.relatedTarget && unpinFocus.current?.button === event.currentTarget) unpinFocus.current = null;
                }}
                onClick={event => {
                  if (pending) return;
                  const button = event.currentTarget;
                  if (button.ownerDocument.activeElement === button) {
                    const index = visible.findIndex(item => item.id === pin.id);
                    const neighbours = [...visible.slice(index + 1), ...visible.slice(0, index).reverse()];
                    unpinFocus.current = { button, neighbours: neighbours.map(item => item.id) };
                  }
                  reorder.reset();
                  unpin.mutate({ itemType: pin.itemType, itemId: pin.itemId });
                }}><span aria-hidden="true">×</span></IconButton>
            </div>
          )} />
        {error && <p role="alert" className="mt-2 px-2.5 text-caption text-warning-ink">{message}</p>}
      </>}
      {query.isError && (
        <div className="flex flex-wrap items-center gap-x-2 px-2.5 text-caption text-muted">
          <p>{t("sidebarPinsLoadFailed")}</p>
          <Button variant="ghost" size="sm" loading={query.isFetching} className="min-h-6! px-2! py-0!"
            onClick={() => { void query.refetch(); }}>{t("retry")}</Button>
        </div>
      )}
    </section>
  );
}
