import { expect, it } from "vitest";
import { merge } from "./merge.ts";

it("keeps disjoint replacements at their original indices", () => {
  let wrong = 0,
    conflicts = 0,
    total = 0;
  for (let mask = 0; mask < 243; mask++) {
    const base = Array.from(
      { length: 5 },
      (_, i) => "abc"[Math.floor(mask / 3 ** i) % 3]!,
    );
    for (let a = 0; a < 5; a++)
      for (let b = 0; b < 5; b++) {
        if (a === b) continue;
        const left = [...base],
          right = [...base];
        left[a] = "Local";
        right[b] = "Remote";
        const result = merge(
          base.join("\n\n"),
          left.join("\n\n"),
          right.join("\n\n"),
        );
        left[b] = "Remote";
        total++;
        if (result === null) conflicts++;
        else if (result !== left.join("\n\n")) wrong++;
      }
  }
  console.info({ total, wrong, conflicts });
  expect(wrong).toBe(0);
}, 120_000);

it("merges edits at the ends of large repeated documents within budget", () => {
  for (const repeats of [4000, 8000, 95324]) {
    const base =
      "Alpha\n\n" + "- [ ] Confirmed\n\n---\n\n".repeat(repeats) + "Omega";
    const start = performance.now();
    const result = merge(base, "A" + base.slice(5), base.slice(0, -5) + "Z");
    const elapsed = performance.now() - start;
    console.info({ bytes: base.length, elapsed });
    expect(elapsed).toBeLessThan(3000);
    expect(result === "A" + base.slice(5, -5) + "Z").toBe(true);
  }
});
it("refuses a large unmatched window even when the writers edit different blocks", () => {
  const base = Array.from({ length: 4200 }, (_, i) => String(i));
  const left = base.map((value, i) => (i % 2 ? value : "left"));
  const right = base.map((value, i) => (i % 2 ? "right" : value));
  expect(
    merge(base.join("\n\n"), left.join("\n\n"), right.join("\n\n")),
  ).toBeNull();
});
