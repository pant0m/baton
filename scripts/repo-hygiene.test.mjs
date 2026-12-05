import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";

const root = new URL("..", import.meta.url);
// Home directories in fixtures must use one of these placeholder account names; anything else is likely a real machine path.
const placeholderAccounts = new Set(["alice", "bob", "user", "dev", "daemon", "me", "someone", "example", "you", "runner", "secret-home", "antigravity"]);
const homePath = /(?:\/Users\/|\/home\/|[A-Za-z]:\\\\?Users\\\\?)([A-Za-z0-9._-]+)[\\/]/g;
const coAuthoredByLine = /^[ \t]*co-authored-by:/im;
const aiIdentity = /(?:\bclaude\b|\banthropic\b|noreply@anthropic\.com|\bcodex\b|noreply@openai\.com|\bgemini\b|\bantigravity\b)/i;
const coAuthorGuardBase = "c439ee9a9c71ec2a6b48ce6c4c12a872cbf163eb";

function findCommitAttributionViolations(commits) {
  const offenders = [];
  for (const { sha, author, committer, body } of commits) {
    if (coAuthoredByLine.test(body)) offenders.push(`${sha}: contains Co-Authored-By trailer`);
    if (aiIdentity.test(author) || aiIdentity.test(committer)) offenders.push(`${sha}: AI git author/committer (${author} / ${committer})`);
  }
  return offenders;
}

function commitsSinceGuardBase() {
  let range = `${coAuthorGuardBase}..HEAD`;
  try {
    execFileSync("git", ["merge-base", "--is-ancestor", coAuthorGuardBase, "HEAD"], { cwd: root, stdio: "ignore" });
  } catch {
    try {
      execFileSync("git", ["cat-file", "-e", `${coAuthorGuardBase}^{commit}`], { cwd: root, stdio: "ignore" });
      return [];
    } catch {
      range = "-n1";
    }
  }
  const raw = execFileSync(
    "git",
    ["log", range, "--format=%h%x1f%an <%ae>%x1f%cn <%ce>%x1f%B%x1e"],
    { cwd: root, encoding: "utf8" },
  );
  return raw
    .split("\x1e")
    .map(entry => entry.trim())
    .filter(Boolean)
    .map(entry => {
      const [sha, author, committer, body = ""] = entry.split("\x1f");
      return { sha, author, committer, body };
    })
    .filter(({ sha }) => !coAuthorGuardBase.startsWith(sha));
}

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
  const real = ["", "Users", "jane", "Library"].join("/");
  assert.deepEqual(found(`open ${real} and C:\\Users\\bob\\x`), ["jane"]);
  assert.deepEqual(found("/home/alice/.baton and /Users/dev/repo"), []);
});

test("new commits do not contain Co-Authored-By trailers or AI git authors", () => {
  assert.deepEqual(
    findCommitAttributionViolations(commitsSinceGuardBase()),
    [],
    "Remove Co-Authored-By trailers and keep only the user's git author/committer identity",
  );
});

test("the commit attribution check flags Co-Authored-By trailers and AI authors", () => {
  assert.deepEqual(
    findCommitAttributionViolations([
      {
        sha: "abc1234",
        author: "Alice <alice@example.com>",
        committer: "Alice <alice@example.com>",
        body: "feat: add filter\n\nCo-Authored-By: Assistant <noreply@anthropic.com>\n",
      },
      {
        sha: "def5678",
        author: "Claude <noreply@anthropic.com>",
        committer: "Alice <alice@example.com>",
        body: "fix: clean commit",
      },
      {
        sha: "9012345",
        author: "Alice <alice@example.com>",
        committer: "Alice <alice@example.com>",
        body: "docs: explain Co-Authored-By policy inline without trailer",
      },
    ]),
    [
      "abc1234: contains Co-Authored-By trailer",
      "def5678: AI git author/committer (Claude <noreply@anthropic.com> / Alice <alice@example.com>)",
    ],
  );
});
