/**
 * I prebuild npm di node-pty arrivano senza bit di esecuzione su spawn-helper
 * (pnpm non lo ripristina): senza questo fix la spawn del PTY fallisce su
 * macOS con "posix_spawnp failed".
 */
import { chmodSync, existsSync, readdirSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";

if (process.platform !== "win32") {
  try {
    const require = createRequire(import.meta.url);
    const prebuilds = join(dirname(require.resolve("node-pty/package.json")), "prebuilds");
    if (existsSync(prebuilds)) {
      for (const platform of readdirSync(prebuilds)) {
        const helper = join(prebuilds, platform, "spawn-helper");
        if (existsSync(helper)) {
          chmodSync(helper, 0o755);
        }
      }
    }
  } catch (error) {
    console.warn("fix-node-pty-perms: skipped:", error.message);
  }
}
