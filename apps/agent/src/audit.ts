import { appendFileSync, mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import type { Identity, Operation } from "@nyra/protocol";

const AUDIT_LOG_PATH = process.env.NYRA_AUDIT_LOG_PATH ?? join("data", "audit.log");

mkdirSync(dirname(AUDIT_LOG_PATH), { recursive: true });

export function recordAudit(entry: {
  requestId: string;
  operation: Operation;
  identity: Identity;
  outcome: "success" | "error";
  detail?: string;
}): void {
  const line = {
    timestamp: new Date().toISOString(),
    requestId: entry.requestId,
    operationType: entry.operation.type,
    identity: entry.identity,
    outcome: entry.outcome,
    detail: entry.detail,
  };
  appendFileSync(AUDIT_LOG_PATH, JSON.stringify(line) + "\n", "utf8");
}
