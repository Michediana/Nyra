import { existsSync } from "node:fs";
import type {
  AppId,
  PkgApplyOperation,
  PkgApplyResult,
  PkgJob,
  PkgJobOperation,
  PkgServiceRestartOperation,
  PkgStatusOperation,
  PkgStatusResult,
} from "@nyra/protocol";
import type { AdapterOutcome } from "../adapters/agent-adapter.js";
import { pkgJobs } from "../jobs.js";
import { aptPackageManager } from "./apt-manager.js";
import { createBrewPackageManager, findBrewBinary } from "./brew-manager.js";
import { createSimulatedPackageManager } from "./simulated-manager.js";

/** Confine tra le operazioni pkg.* e il gestore pacchetti della piattaforma. */
export interface PackageManager {
  status(): Promise<AdapterOutcome<PkgStatusResult>>;
  apply(operation: PkgApplyOperation): Promise<AdapterOutcome<PkgApplyResult>>;
  /** Il riavvio passa dal gestore perché il meccanismo è per-piattaforma:
   * systemctl su Linux, brew services (launchd) su macOS. */
  restartService(appId: AppId): Promise<AdapterOutcome<null>>;
}

export function jobStatus(jobId: string): AdapterOutcome<PkgJob> {
  const job = pkgJobs.get(jobId);
  if (!job) {
    return { ok: false, error: "job non trovato (potrebbe essere scaduto)" };
  }
  return { ok: true, result: job };
}

function unsupportedPackageManager(message: string): PackageManager {
  return {
    async status() {
      return {
        ok: true,
        result: { supported: false, platformMessage: message, apps: [] },
      };
    },
    async apply() {
      return { ok: false, error: message };
    },
    async restartService() {
      return { ok: false, error: message };
    },
  };
}

/** Linux con apt e macOS con Homebrew operano davvero; su Windows (macchina
 * di sviluppo) si passa a un gestore simulato in-memory, segnalato nella UI.
 * NYRA_PKG_SIMULATE=1 forza la simulazione su qualunque piattaforma. */
export function createPackageManager(): PackageManager {
  if (process.env.NYRA_PKG_SIMULATE === "1") {
    console.warn("[agent] NYRA_PKG_SIMULATE=1: gestore pacchetti simulato");
    return createSimulatedPackageManager();
  }
  if (process.platform === "darwin") {
    const brew = findBrewBinary();
    if (brew) {
      console.log(`[agent] gestore pacchetti: Homebrew (${brew})`);
      return createBrewPackageManager(brew);
    }
    return unsupportedPackageManager(
      "Homebrew non trovato: installalo da https://brew.sh per usare l'App Store su macOS",
    );
  }
  if (process.platform !== "linux") {
    console.warn(
      `[agent] nessun gestore pacchetti reale su ${process.platform}: uso la simulazione`,
    );
    return createSimulatedPackageManager();
  }
  if (!existsSync("/usr/bin/apt-get")) {
    return unsupportedPackageManager(
      "questa distribuzione non è supportata: l'App Store richiede apt (Debian/Ubuntu)",
    );
  }
  return aptPackageManager;
}

const packageManager = createPackageManager();

/** Metodi pkg.* condivisi dagli adapter (la scelta del gestore è già
 * per-piattaforma qui dentro, come fsAdapterMethods per il filesystem). */
export const pkgAdapterMethods = {
  pkgStatus(_operation: PkgStatusOperation): Promise<AdapterOutcome<PkgStatusResult>> {
    return packageManager.status();
  },
  pkgApply(operation: PkgApplyOperation): Promise<AdapterOutcome<PkgApplyResult>> {
    return packageManager.apply(operation);
  },
  async pkgJob(operation: PkgJobOperation): Promise<AdapterOutcome<PkgJob>> {
    return jobStatus(operation.payload.jobId);
  },
  pkgServiceRestart(operation: PkgServiceRestartOperation): Promise<AdapterOutcome<null>> {
    return packageManager.restartService(operation.payload.appId);
  },
};
