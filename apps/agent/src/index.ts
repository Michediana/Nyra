import { createServer } from "node:net";
import { mkdirSync, rmSync } from "node:fs";
import { dirname } from "node:path";
import {
  AgentRequest,
  FrameDecoder,
  encodeFrame,
  defaultSocketPath,
  isNamedPipePath,
  type AgentResponse,
  type Operation,
} from "@nyra/protocol";
import { recordAudit } from "./audit.js";
import { createAgentAdapter, type AdapterOutcome } from "./adapters/agent-adapter.js";

const adapter = createAgentAdapter();
const socketPath = defaultSocketPath();

// Le named pipe di Windows vivono nel namespace kernel, non sul filesystem:
// solo i socket Unix hanno una directory da creare e un file stale da rimuovere.
if (!isNamedPipePath(socketPath)) {
  mkdirSync(dirname(socketPath), { recursive: true });
  rmSync(socketPath, { force: true });
}

const server = createServer((socket) => {
  const decoder = new FrameDecoder();

  socket.on("data", (chunk) => {
    let messages: unknown[];
    try {
      messages = decoder.push(Buffer.from(chunk));
    } catch (error) {
      console.error("[agent] invalid frame, closing connection", error);
      socket.destroy();
      return;
    }

    for (const raw of messages) {
      handleMessage(raw)
        .catch((error): AgentResponse => {
          console.error("[agent] unexpected error handling message", error);
          const id =
            typeof raw === "object" && raw !== null && typeof (raw as { id?: unknown }).id === "string"
              ? (raw as { id: string }).id
              : "unknown";
          return { id, ok: false, error: "internal agent error" };
        })
        .then((response) => {
          if (!socket.destroyed) {
            socket.write(encodeFrame(response));
          }
        });
    }
  });

  socket.on("error", (error) => {
    console.error("[agent] socket error", error);
  });
});

function dispatch(operation: Operation): Promise<AdapterOutcome> {
  switch (operation.type) {
    case "service.restart":
      return adapter.restartService(operation);
    case "user.create":
      return adapter.createUser(operation);
    case "firewall.rule.add":
      return adapter.addFirewallRule(operation);
    case "fs.list":
      return adapter.listFiles(operation);
    case "fs.mkdir":
      return adapter.makeDirectory(operation);
    case "fs.rename":
      return adapter.renameEntry(operation);
    case "fs.delete":
      return adapter.deleteEntry(operation);
    case "fs.read":
      return adapter.readFile(operation);
    case "fs.write":
      return adapter.writeFile(operation);
    case "fs.copy":
      return adapter.copyEntry(operation);
    case "fs.move":
      return adapter.moveEntry(operation);
  }
}

async function handleMessage(raw: unknown): Promise<AgentResponse> {
  const parsed = AgentRequest.safeParse(raw);
  if (!parsed.success) {
    return { id: "unknown", ok: false, error: `invalid request: ${parsed.error.message}` };
  }

  const { id, identity, operation } = parsed.data;
  const outcome = await dispatch(operation);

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

server.listen(socketPath, () => {
  console.log(`[agent] listening on ${socketPath} (adapter: ${adapter.platform})`);
});
