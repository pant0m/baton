import { createConnection } from "node:net";

export function controlStack(
  command:
    | `reset-epoch ${string} ${string}`
    | `oversize ${string} ${string}`
    | `oversize-word ${string} ${string}`
    | "enable-live"
    | "disable-live"
    | "kill-live"
    | "start-live"
    | "stop"
    | "start"
    | `member ${string} ${string}`
    | `expire-runtime ${string} ${string}`,
) {
  const path = process.env.BATON_E2E_CONTROL;
  if (!path)
    throw new Error("The end-to-end server control socket is unavailable");
  return new Promise<void>((resolve, reject) => {
    const socket = createConnection(path, () => socket.end(command));
    let response = "";
    socket.setEncoding("utf8").on("data", (chunk) => {
      response += chunk;
    });
    socket.on("error", reject);
    socket.on("end", () =>
      response === "ok"
        ? resolve()
        : reject(new Error(`End-to-end control command failed: ${command}`)),
    );
  });
}
