import assert from "node:assert/strict";
import { test } from "node:test";
import { realtimeUrl } from "./realtime-url.ts";

const workspaceId = "b0804dbc-8487-4c2c-9819-239c07ea6fb0";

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

test("ignores overrides that are not absolute WebSocket URLs", () => {
  for (const override of ["/api/realtime", "https://socket.test", "wss://socket.test/realtime#fragment"]) {
    assert.equal(realtimeUrl(new URL("https://baton.test"), workspaceId, override),
      `wss://baton.test/api/realtime?workspace_id=${workspaceId}`);
  }
});
