import { randomUUID } from "node:crypto";
import { connect } from "node:net";
import {
  AgentResponse,
  FrameDecoder,
  encodeFrame,
  defaultSocketPath,
  type Identity,
  type Operation,
} from "@nyra/protocol";

const socketPath = defaultSocketPath();

const DEFAULT_TIMEOUT_MS = 30_000;

export function sendOperation(
  operation: Operation,
  identity: Identity,
  timeoutMs = DEFAULT_TIMEOUT_MS,
): Promise<AgentResponse> {
  return new Promise((resolve, reject) => {
    const id = randomUUID();
    const socket = connect(socketPath);
    const decoder = new FrameDecoder();
    let settled = false;

    const fail = (error: Error) => {
      if (settled) return;
      settled = true;
      socket.destroy();
      reject(error);
    };

    socket.setTimeout(timeoutMs, () => {
      fail(new Error(`agent did not respond within ${timeoutMs}ms`));
    });

    socket.on("connect", () => {
      socket.write(encodeFrame({ id, identity, operation }));
    });

    socket.on("data", (chunk) => {
      let messages: unknown[];
      try {
        messages = decoder.push(Buffer.from(chunk));
      } catch (error) {
        fail(error instanceof Error ? error : new Error(String(error)));
        return;
      }
      for (const raw of messages) {
        const parsed = AgentResponse.safeParse(raw);
        if (parsed.success && parsed.data.id === id) {
          settled = true;
          socket.end();
          resolve(parsed.data);
          return;
        }
      }
    });

    socket.on("error", (error) => {
      fail(error);
    });

    socket.on("close", () => {
      fail(new Error("agent connection closed before a response was received"));
    });
  });
}
