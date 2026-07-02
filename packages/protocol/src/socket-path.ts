import { tmpdir } from "node:os";
import { join } from "node:path";

export function defaultSocketPath(): string {
  return process.env.NYRA_AGENT_SOCKET_PATH ?? join(tmpdir(), "nyra-agent.sock");
}
