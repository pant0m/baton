"use client";

import { t, useLanguage, type MessageKey } from "@baton/views/i18n";

export function PageTitle({ message = "appName" }: { message?: MessageKey }) {
  useLanguage();
  return <title>{message === "appName" ? t(message) : `${t(message)} | ${t("appName")}`}</title>;
}
