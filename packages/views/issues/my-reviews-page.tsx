"use client";
import { myReviewsQuery, paths } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { format, t } from "../i18n";
import { useAuth } from "../layout/auth-guard";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { LoadFeedback } from "../settings/settings-controls";

export function useMyReviews() {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  return useQuery(myReviewsQuery(api, workspace.id, me.user.id));
}

export function MyReviewsPage() {
  const query = useMyReviews();
  const { slug } = useWorkspace();
  return (
    <section className="mx-auto grid max-w-3xl gap-5">
      <h1 className="text-title font-semibold">{t("myReviews")}</h1>
      <LoadFeedback queries={[query]} />
      {query.data &&
        (query.data.reviews.length ? (
          <ul className="divide-y divide-divider">
            {query.data.reviews.map((r) => (
              <li key={r.id} className="flex justify-between gap-3 py-3">
                <NavigationLink href={paths.issue(slug, r.identifier)}>
                  {r.identifier} · {r.title}
                </NavigationLink>
                <span className="text-caption text-muted">{format(t("reviewVersion"), { round: r.round })}</span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-muted">{t("reviewEmpty")}</p>
        ))}
    </section>
  );
}
