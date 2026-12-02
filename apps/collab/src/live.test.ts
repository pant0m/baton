import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test, vi } from "vitest";
import * as Y from "yjs";
import { markdown, patch } from "./body";

test("rebuilds an old BOM checkpoint from the matching Markdown revision", async () => {
  const stateDir = mkdtempSync(join(tmpdir(), "baton-bom-"));
  vi.stubEnv("BATON_COLLAB_STATE_DIR", stateDir);
  try {
    const { Live } = await import("./live");
    const legacy = new Y.Doc(),
      restored = new Y.Doc();
    patch(legacy, "Intro\n# Head\n\nLast");
    legacy.getXmlFragment("body").insert(0, [new Y.XmlElement("paragraph")]);
    const content = "\uFEFFIntro\n# Head\n\nLast";
    new Live(
      restored,
      {
        type: "member",
        id: "writer",
        doc: "doc",
        workspace: "workspace",
        epoch: "epoch",
        name: "",
        avatar: "",
        exp: 0,
      },
      {
        content,
        revision: 1,
        state_revision: 1,
        epoch: "epoch",
        state: Buffer.from(Y.encodeStateAsUpdate(legacy)).toString("base64"),
      },
    );
    expect(markdown(restored)).toBe(content);
    expect(restored.getXmlFragment("body").length).toBe(3);
    restored.destroy();
    legacy.destroy();
  } finally {
    vi.unstubAllEnvs();
    rmSync(stateDir, { recursive: true, force: true });
  }
});
