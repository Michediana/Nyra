import { tmpdir } from "node:os";
import { join } from "node:path";

/** Named pipes live in the NT object namespace, not on the filesystem:
 * they need no parent directory and no unlink before listening. */
export function isNamedPipePath(path: string): boolean {
  return path.startsWith("\\\\.\\pipe\\") || path.startsWith("\\\\?\\pipe\\");
}

export function defaultSocketPath(): string {
  const fromEnv = process.env.NYRA_AGENT_SOCKET_PATH;
  if (fromEnv) {
    return fromEnv;
  }
  if (process.platform === "win32") {
    return "\\\\.\\pipe\\nyra-agent";
  }
  return join(tmpdir(), "nyra-agent.sock");
}
