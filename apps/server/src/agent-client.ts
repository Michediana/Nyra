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

export function sendOperation(operation: Operation, identity: Identity): Promise<AgentResponse> {
  return new Promise((resolve, reject) => {
    const id = randomUUID();
    const socket = connect(socketPath);
    const decoder = new FrameDecoder();

    socket.on("connect", () => {
      socket.write(encodeFrame({ id, identity, operation }));
    });

    socket.on("data", (chunk) => {
      for (const raw of decoder.push(Buffer.from(chunk))) {
        const parsed = AgentResponse.safeParse(raw);
        if (parsed.success && parsed.data.id === id) {
          socket.end();
          resolve(parsed.data);
        }
      }
    });

    socket.on("error", (error) => {
      reject(error);
    });
  });
}
