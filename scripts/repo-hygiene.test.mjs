import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";

const root = new URL("..", import.meta.url);
// Home directories in fixtures must use one of these placeholder account names; anything else is likely a real machine path.
const placeholderAccounts = new Set(["alice", "bob", "user", "dev", "daemon", "me", "someone", "example", "you", "runner", "secret-home", "antigravity"]);
const homePath = /(?:\/Users\/|\/home\/|[A-Za-z]:\\\\?Users\\\\?)([A-Za-z0-9._-]+)[\\/]/g;

function trackedTextFiles() {
  const files = execFileSync("git", ["ls-files", "-z"], { cwd: root, encoding: "utf8" }).split("\0").filter(Boolean);
  return files.filter(file => !/\.(png|jpe?g|gif|webp|ico|icns|woff2?|ttf|zip|gz|mp4|pdf)$/i.test(file));
}

test("tracked files do not contain real home-directory paths", () => {
  const offenders = [];
  for (const file of trackedTextFiles()) {
    let text;
    try {
      text = readFileSync(new URL(file, root), "utf8");
    } catch {
      continue;
    }
    for (const match of text.matchAll(homePath)) {
      if (!placeholderAccounts.has(match[1].toLowerCase())) offenders.push(`${file}: ${match[0]}`);
    }
  }
  assert.deepEqual(offenders, [], "Replace machine paths with a placeholder account such as /Users/alice/");
});

test("the home-path check flags real accounts and allows placeholders", () => {
  const found = text => [...text.matchAll(homePath)].map(match => match[1]).filter(name => !placeholderAccounts.has(name.toLowerCase()));
  const unlistedAccount = "jane";
  assert.deepEqual(found(`open /Users/${unlistedAccount}/Library and C:\\Users\\bob\\x`), [unlistedAccount]);
  assert.deepEqual(found("/home/alice/.baton and /Users/dev/repo"), []);
});
