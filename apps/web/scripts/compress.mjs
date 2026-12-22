/* Affianca a ogni file della build la versione .gz: il server la invia così
 * com'è, senza spendere CPU e memoria per comprimere a ogni richiesta. */
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { join } from "node:path";
import { constants, gzipSync } from "node:zlib";

const root = fileURLToPath(new URL("../build/client/", import.meta.url));

for (const name of readdirSync(root, { recursive: true })) {
  if (!/\.(js|css|html|svg|json|ttf)$/.test(name)) continue;
  const file = join(root, name);
  const content = readFileSync(file);
  const compressed = gzipSync(content, { level: constants.Z_BEST_COMPRESSION });
  if (compressed.length < content.length) writeFileSync(`${file}.gz`, compressed);
}
