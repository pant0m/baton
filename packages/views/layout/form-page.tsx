import type { ReactNode } from "react";

export function FormPage({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className="mx-auto w-full max-w-md px-5 py-14 sm:py-24">
      <div className="grid gap-5 rounded-panel border border-divider bg-surface p-6 shadow-(--shadow-card) sm:p-8">
        <h1 className="text-title font-semibold tracking-tight">{title}</h1>
        {children}
      </div>
    </main>
  );
}
