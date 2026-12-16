import { createHmac } from "node:crypto";
import { expect, test } from "vitest";
import { resourceKey, roomName, verify } from "./ticket";

const secret = "test-only-secret-at-least-32-bytes";
function sign(claims: object) {
  const payload = Buffer.from(JSON.stringify(claims)).toString("base64url");
  return (
    payload +
    "." +
    createHmac("sha256", secret).update(payload).digest("base64url")
  );
}
const ids = {
  workspace: crypto.randomUUID(),
  doc: crypto.randomUUID(),
  epoch: crypto.randomUUID(),
  id: crypto.randomUUID(),
};
const base = { ...ids, type: "member", name: "A", avatar: "", exp: Date.now() / 1000 + 60 };

test("doc rooms keep their name and issue rooms are namespaced", () => {
  expect(roomName(base as never)).toBe(ids.doc + "/" + ids.epoch);
  const issue = { ...base, kind: "issue" as const };
  expect(roomName(issue as never)).toBe("issue/" + ids.doc + "/" + ids.epoch);
  expect(resourceKey(issue)).toBe("issue-" + ids.doc);
  expect(resourceKey(base)).toBe(ids.doc);
});

test("a ticket admits only the room of its own kind", () => {
  const doc = sign(base);
  const issue = sign({ ...base, kind: "issue" });
  expect(verify(doc, ids.doc + "/" + ids.epoch, secret).doc).toBe(ids.doc);
  expect(verify(issue, "issue/" + ids.doc + "/" + ids.epoch, secret).kind).toBe(
    "issue",
  );
  expect(() => verify(doc, "issue/" + ids.doc + "/" + ids.epoch, secret)).toThrow(
    "rejected",
  );
  expect(() => verify(issue, ids.doc + "/" + ids.epoch, secret)).toThrow(
    "rejected",
  );
  expect(() =>
    verify(sign({ ...base, kind: "project" }), ids.doc + "/" + ids.epoch, secret),
  ).toThrow("rejected");
  expect(() =>
    verify(issue, "issue/" + ids.doc + "/" + crypto.randomUUID(), secret),
  ).toThrow("stale_epoch");
});

test("verify validates optional formation scope claims on doc tickets", () => {
  const projectId = crypto.randomUUID();
  const scoped = sign({
    ...base,
    scope: {
      visibility: "workspace",
      owner_user_id: ids.id,
      project_id: projectId,
    },
  });
  expect(verify(scoped, ids.doc + "/" + ids.epoch, secret).scope).toEqual({
    visibility: "workspace",
    owner_user_id: ids.id,
    project_id: projectId,
  });
  expect(() =>
    verify(
      sign({ ...base, scope: { visibility: "unknown" } }),
      ids.doc + "/" + ids.epoch,
      secret,
    ),
  ).toThrow("rejected");
  expect(() =>
    verify(
      sign({ ...base, scope: { visibility: "workspace", project_id: "not-a-uuid" } }),
      ids.doc + "/" + ids.epoch,
      secret,
    ),
  ).toThrow("rejected");
});
