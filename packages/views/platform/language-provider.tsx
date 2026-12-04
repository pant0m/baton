"use client";

import { ApiError, meQueryOptions, useUpdateMeMutation } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { activateLanguage, detectLanguage } from "../i18n";
import { useApi } from "./api-context";

export function LanguageProvider({ children, publicPage = false }: { children: ReactNode; publicPage?: boolean }) {
  const api = useApi();
  const profile = useQuery({ ...meQueryOptions(api), enabled: !publicPage });
  const { mutate } = useUpdateMeMutation(api);
  const signedOut = profile.error instanceof ApiError && profile.error.status === 401;
  const user = publicPage || signedOut ? undefined : profile.data?.user;
  const userId = user?.id;
  const preference = user?.interfaceLanguage;

  useEffect(() => {
    const browserLanguage = detectLanguage(navigator.languages[0] ?? navigator.language);
    const controller = new AbortController();
    void activateLanguage(preference ?? browserLanguage, controller.signal).catch((cause: unknown) => {
      console.error("Could not load interface language", cause);
    });
    if (userId && preference === null) {
      mutate({ interfaceLanguage: browserLanguage, interfaceLanguageIfUnset: true });
    }
    return () => controller.abort();
  }, [mutate, preference, userId]);

  return children;
}
