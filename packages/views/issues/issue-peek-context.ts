import { createContext, useContext } from "react";

interface IssuePeekContextValue {
  peekIssueId: string | null;
  openPeek: (issueId: string) => void;
  closePeek: () => void;
}

export const IssuePeekContext = createContext<IssuePeekContextValue | null>(null);

export function useOptionalIssuePeek() {
  return useContext(IssuePeekContext);
}
