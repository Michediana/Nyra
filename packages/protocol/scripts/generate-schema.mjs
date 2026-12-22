/* Genera i file che agent e server Go prendono da @nyra/protocol: lo schema
 * delle richieste e il catalogo delle applicazioni.
 *
 *   node scripts/generate-schema.mjs          scrive i file
 *   node scripts/generate-schema.mjs --check  fallisce se non sono aggiornati
 *
 * ATTENZIONE: i `.refine()` di Zod non hanno un equivalente in JSON Schema e
 * qui vengono persi in silenzio (FsPath, FsName, SiteSettings): sono riscritti
 * a mano in apps/agent/internal/protocol/refine.go. */
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { z } from "zod";
import { AgentRequest, APP_CATALOG } from "../dist/index.js";

const root = new URL("../../../apps/", import.meta.url);

const files = {
  // io: "input" = la forma che arriva sul socket, prima dei .default()
  "agent/internal/protocol/agent-request.schema.json": z.toJSONSchema(AgentRequest, {
    io: "input",
    target: "draft-2020-12",
  }),
  "agent/internal/packages/catalog.json": APP_CATALOG.map(({ id, name, family, category, serviceName }) => ({
    id,
    name,
    family,
    category,
    serviceName,
  })),
  // con le descrizioni mostrate dalla UI
  "server/internal/api/catalog.json": APP_CATALOG,
};

const check = process.argv.includes("--check");
for (const [name, content] of Object.entries(files)) {
  const target = fileURLToPath(new URL(name, root));
  const output = JSON.stringify(content, null, 2) + "\n";
  if (!check) {
    writeFileSync(target, output);
    console.log(`scritto ${target}`);
    continue;
  }
  let current = "";
  try {
    current = readFileSync(target, "utf8").replaceAll("\r\n", "\n");
  } catch {
    /* file mancante: trattato come non aggiornato */
  }
  if (current !== output) {
    console.error(`${name} non aggiornato: esegui \`pnpm --filter @nyra/protocol schema\``);
    process.exitCode = 1;
  }
}
