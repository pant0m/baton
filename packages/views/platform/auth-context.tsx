"use client";

import type { Me, useDeleteAccountMutation, useLogoutMutation } from "@baton/core";
import { createContext, useContext } from "react";

export type Auth = {
  me: Me;
  logout: ReturnType<typeof useLogoutMutation>;
  /** Lives here like logout, so the redirect to sign-in survives the confirmation dialog closing. */
  deleteAccount: ReturnType<typeof useDeleteAccountMutation>;
};

/** Provided by AuthGuard once the signed-in member is known. */
export const AuthContext = createContext<Auth | null>(null);

export function useAuth() {
  const auth = useContext(AuthContext);
  if (!auth) throw new Error("AuthGuard is required");
  return auth;
}
