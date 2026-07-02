import { randomBytes } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname } from "node:path";

const DEV_SECRET_PATH = "./data/session-secret";

export function getSessionSecret(): string {
  const fromEnv = process.env.SESSION_SECRET;
  if (fromEnv) {
    return fromEnv;
  }

  if (existsSync(DEV_SECRET_PATH)) {
    return readFileSync(DEV_SECRET_PATH, "utf8").trim();
  }

  console.warn(
    "[server] SESSION_SECRET non impostato: genero un secret di sviluppo persistito in " +
      DEV_SECRET_PATH +
      ". In produzione imposta SESSION_SECRET esplicitamente.",
  );
  const secret = randomBytes(32).toString("hex");
  mkdirSync(dirname(DEV_SECRET_PATH), { recursive: true });
  writeFileSync(DEV_SECRET_PATH, secret, "utf8");
  return secret;
}
