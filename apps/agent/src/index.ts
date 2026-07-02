import { createServer } from "node:net";
import { mkdirSync, rmSync } from "node:fs";
import { dirname } from "node:path";
import {
  AgentRequest,
  FrameDecoder,
  encodeFrame,
  defaultSocketPath,
  type AgentResponse,
} from "@nyra/protocol";
import { recordAudit } from "./audit.js";
import { handleServiceRestart } from "./handlers/serviceRestart.js";

const socketPath = defaultSocketPath();
mkdirSync(dirname(socketPath), { recursive: true });
rmSync(socketPath, { force: true });

const server = createServer((socket) => {
  const decoder = new FrameDecoder();

  socket.on("data", (chunk) => {
    for (const raw of decoder.push(Buffer.from(chunk))) {
      void handleMessage(raw).then((response) => {
        socket.write(encodeFrame(response));
      });
    }
  });

  socket.on("error", (error) => {
    console.error("[agent] socket error", error);
  });
});

async function handleMessage(raw: unknown): Promise<AgentResponse> {
  const parsed = AgentRequest.safeParse(raw);
  if (!parsed.success) {
    return { id: "unknown", ok: false, error: `invalid request: ${parsed.error.message}` };
  }

  const { id, identity, operation } = parsed.data;

  switch (operation.type) {
    case "service.restart": {
      const outcome = await handleServiceRestart(operation);
      recordAudit({
        requestId: id,
        operation,
        identity,
        outcome: outcome.ok ? "success" : "error",
        detail: outcome.ok ? undefined : outcome.error,
      });
      return outcome.ok
        ? { id, ok: true, result: outcome.result }
        : { id, ok: false, error: outcome.error };
    }
    case "user.create":
    case "firewall.rule.add": {
      recordAudit({
        requestId: id,
        operation,
        identity,
        outcome: "error",
        detail: "not implemented",
      });
      return { id, ok: false, error: "not implemented" };
    }
  }
}

server.listen(socketPath, () => {
  console.log(`[agent] listening on ${socketPath}`);
});
