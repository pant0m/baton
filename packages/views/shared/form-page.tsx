import type { ReactNode } from "react";
import { BrandLockup } from "./brand-lockup";

export function FormPage({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className="mx-auto grid w-full max-w-md gap-6 px-5 py-14 sm:py-24">
      <BrandLockup className="justify-center" />
      <div className="grid gap-5 rounded-panel border border-divider bg-surface p-6 shadow-(--shadow-card) sm:p-8">
        <h1 className="text-title font-semibold tracking-tight">{title}</h1>
        {children}
      </div>
    </main>
  );
}
