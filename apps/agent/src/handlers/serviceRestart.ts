import { execFile } from "node:child_process";
import type { ServiceRestartOperation } from "@nyra/protocol";

export function handleServiceRestart(
  operation: ServiceRestartOperation,
): Promise<{ ok: true; result: { stdout: string } } | { ok: false; error: string }> {
  return new Promise((resolve) => {
    execFile(
      "systemctl",
      ["restart", operation.payload.service],
      (error, stdout, stderr) => {
        if (error) {
          resolve({ ok: false, error: stderr.trim() || error.message });
          return;
        }
        resolve({ ok: true, result: { stdout: stdout.trim() } });
      },
    );
  });
}
