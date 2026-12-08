import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { splitChunks } from "./chunks.ts";

it("agrees on byte boundaries and preserves every byte", () => {
  const cwd = new URL("../../server/", import.meta.url);
  const { chunks } = JSON.parse(
    readFileSync(new URL("internal/docmerge/testdata/cases.json", cwd), "utf8"),
  ) as { chunks: [string, string[]][] };
  for (const [input, expected] of chunks)
    expect(splitChunks(input)).toEqual(expected);
  let state = 7;
  const next = (n: number) =>
    ((state = (Math.imul(state, 1664525) + 1013904223) >>> 0) >>> 8) % n;
  const tokens = [
    "\n",
    "\n\n",
    "\t",
    " ",
    "\r",
    "~~",
    "```",
    "😀",
    "\uFEFF",
    "\0",
  ].map((s) => Buffer.from(s));
  const inputs = Array.from({ length: 10000 }, () =>
    Buffer.concat(
      Array.from({ length: next(50) }, () =>
        next(2) ? tokens[next(tokens.length)]! : Buffer.from([next(256)]),
      ),
    ),
  );
  const go: string[][] = JSON.parse(
    execFileSync("go", ["run", "./internal/docmerge/testdata/split.go"], {
      cwd,
      input: JSON.stringify(inputs.map((b) => b.toString("base64"))),
      maxBuffer: 16 << 20,
      encoding: "utf8",
    }),
  );
  for (const [i, bytes] of inputs.entries()) {
    const raw = bytes.toString("latin1"),
      parts = splitChunks(raw);
    expect(parts.join("")).toBe(raw);
    expect(
      parts.map((p) => Buffer.from(p, "latin1").toString("base64")),
    ).toEqual(go[i]);
  }
}, 30000);
