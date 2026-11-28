"use client";

import type { Me, useLogoutMutation } from "@baton/core";
import { createContext, useContext } from "react";

export type Auth = { me: Me; logout: ReturnType<typeof useLogoutMutation> };

/** Provided by AuthGuard once the signed-in member is known. */
export const AuthContext = createContext<Auth | null>(null);

export function useAuth() {
  const auth = useContext(AuthContext);
  if (!auth) throw new Error("AuthGuard is required");
  return auth;
}
