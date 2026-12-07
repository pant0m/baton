"use client";

import { useUpdateMeMutation } from "@baton/core";
import { useState } from "react";
import { loadLanguage } from "../i18n";
import { useApi } from "../platform/api-context";

function isInterfaceLanguage(value: string): value is "en" | "zh-CN" {
  return value === "en" || value === "zh-CN";
}

/** Loads the language, then saves it on the account; every language switch in the interface goes through here. */
export function useInterfaceLanguage() {
  const update = useUpdateMeMutation(useApi());
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<unknown>();

  async function change(next: string) {
    if (!isInterfaceLanguage(next)) return;
    setError(undefined);
    setLoading(true);
    try {
      await loadLanguage(next);
      await update.mutateAsync({ interfaceLanguage: next });
    } catch (cause) {
      setError(cause);
    } finally {
      setLoading(false);
    }
  }

  return { change, loading, error };
}
