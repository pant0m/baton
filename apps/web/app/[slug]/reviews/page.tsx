import { MyReviewsPage } from "@baton/views/issues/my-reviews-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("myReviews") };
export default function Reviews() { return <MyReviewsPage />; }
