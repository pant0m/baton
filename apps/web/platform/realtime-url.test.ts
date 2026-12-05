import assert from "node:assert/strict";
import { test } from "node:test";
import { realtimeUrl } from "./realtime-url.ts";

const workspaceId = "b0804dbc-8487-4c2c-9819-239c07ea6fb0";

test("onboarding subscribes to account events through the configured realtime endpoint", () => {
  assert.equal(realtimeUrl(new URL("https://baton.test"), null, "wss://socket.test/custom?route=baton&workspace_id=old"),
    "wss://socket.test/custom?route=baton&scope=personal");
});

test("uses ws on HTTP and keeps the page host and port", () => {
  assert.equal(realtimeUrl(new URL("http://baton.test:3000/work/issues"), workspaceId),
    `ws://baton.test:3000/api/realtime?workspace_id=${workspaceId}`);
});

test("uses wss on HTTPS", () => {
  assert.equal(realtimeUrl(new URL("https://baton.test/work/issues"), workspaceId),
    `wss://baton.test/api/realtime?workspace_id=${workspaceId}`);
});

test("uses the configured socket base and replaces its workspace parameter", () => {
  assert.equal(realtimeUrl(new URL("https://baton.test"), workspaceId,
    "wss://socket.test/custom?route=baton&workspace_id=old"),
    `wss://socket.test/custom?route=baton&workspace_id=${workspaceId}`);
});

test("uses the realtime endpoint on an origin-only override", () => {
  assert.equal(realtimeUrl(new URL("https://baton.test"), workspaceId, "wss://socket.test"),
    `wss://socket.test/api/realtime?workspace_id=${workspaceId}`);
});

test("uses the default for an empty override without reporting an error", context => {
  const error = context.mock.method(console, "error", () => {});
  assert.equal(realtimeUrl(new URL("https://baton.test"), workspaceId, ""),
    `wss://baton.test/api/realtime?workspace_id=${workspaceId}`);
  assert.equal(error.mock.callCount(), 0);
});

test("reports each rejected override once with a reason and uses the default", context => {
  const error = context.mock.method(console, "error", () => {});
  for (const [override, reason] of [
    ["/api/realtime", /absolute URL/],
    ["https://socket.test", /ws: or wss:/],
    ["wss://socket.test/realtime#fragment", /fragment/],
    ["wss://socket.test/realtime#", /fragment/],
  ] as const) {
    const before = error.mock.callCount();
    for (let i = 0; i < 2; i++) {
      assert.equal(realtimeUrl(new URL("https://baton.test"), workspaceId, override),
        `wss://baton.test/api/realtime?workspace_id=${workspaceId}`);
    }
    assert.equal(error.mock.callCount(), before + 1);
    assert.match(String(error.mock.calls[before]?.arguments[0]), reason);
  }
});
