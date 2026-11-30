"use client";

import type { ReactNode } from "react";
import { t } from "../i18n";

export function WorkforceHeader({ activeTab, actions }: {
  activeTab: "agents" | "squads";
  actions?: ReactNode;
}) {
  return (
    <header className="flex flex-wrap items-start justify-between gap-3">
      <div className="grid gap-1">
        <h1 className="text-title font-semibold tracking-tight">
          {t(activeTab === "agents" ? "agents" : "navSquads")}
        </h1>
        <p className="text-caption text-muted">{t("workforceSubtitle")}</p>
      </div>
      {actions}
    </header>
  );
}
