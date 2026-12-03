import { DashboardPage } from "@baton/views/dashboard/dashboard-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("navDashboard") };

export default function Dashboard() {
  return <DashboardPage />;
}
