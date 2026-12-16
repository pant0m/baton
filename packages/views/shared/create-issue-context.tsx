"use client";

import { createContext, useContext } from "react";

export interface InitialIssueDraft {
  title?: string;
  description?: string;
  defaultProjectId?: string;
  fromPrivateDoc?: boolean;
}

export type OpenCreateIssueFn = (draft?: InitialIssueDraft) => void;

const CreateIssueContext = createContext<OpenCreateIssueFn | null>(null);

export const CreateIssueProvider = CreateIssueContext.Provider;

export function useOptionalCreateIssue(): OpenCreateIssueFn | null {
  return useContext(CreateIssueContext);
}
