import {
  APP_CATALOG,
  type AppId,
  type AppStatus,
  type PkgAction,
} from "@nyra/protocol";
import { startPkgJob, type JobStep } from "../jobs.js";
import type { PackageManager } from "./manager.js";

const SIMULATED_MESSAGE =
  "modalità simulata: nessuna modifica reale al sistema (gestore pacchetti non disponibile su questa piattaforma)";

const CANDIDATE_VERSIONS: Record<AppId, string> = {
  nginx: "1.26.1-1",
  apache: "2.4.62-1",
  openlitespeed: "1.8.2-1",
  "php8.1": "8.1.31-1",
  "php8.2": "8.2.27-1",
  "php8.3": "8.3.15-1",
  "php8.4": "8.4.2-1",
  "mysql8.0": "8.0.41-1",
  "mysql8.4": "8.4.4-1",
  "mariadb10.11": "10.11.11-1",
  "mariadb11.4": "11.4.5-1",
  "mariadb11.8": "11.8.2-1",
  redis: "7.4.2-1",
  "mongodb7.0": "7.0.16-1",
  "mongodb8.0": "8.0.4-1",
};

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/** Stato in-memory per lo sviluppo della UI: nginx parte installato ma con un
 * aggiornamento disponibile, php8.3 installato e aggiornato, il resto no. */
export function createSimulatedPackageManager(): PackageManager {
  const installedVersions = new Map<AppId, string>([
    ["nginx", "1.24.0-2"],
    ["php8.3", CANDIDATE_VERSIONS["php8.3"]],
  ]);

  const applyStateChange = (appId: AppId, action: PkgAction): void => {
    if (action === "remove") {
      installedVersions.delete(appId);
    } else {
      installedVersions.set(appId, CANDIDATE_VERSIONS[appId]);
    }
  };

  return {
    async status() {
      const apps: AppStatus[] = APP_CATALOG.map((entry) => {
        const installedVersion = installedVersions.get(entry.id) ?? null;
        const candidateVersion = CANDIDATE_VERSIONS[entry.id];
        return {
          id: entry.id,
          available: true,
          installed: installedVersion !== null,
          installedVersion,
          candidateVersion,
          updateAvailable: installedVersion !== null && installedVersion !== candidateVersion,
          serviceState:
            installedVersion !== null && entry.serviceName !== null ? "active" : null,
        };
      });
      return {
        ok: true,
        result: { supported: true, platformMessage: SIMULATED_MESSAGE, apps },
      };
    },

    async apply(operation) {
      const { appId, action } = operation.payload;
      const steps: JobStep[] = [
        {
          label: "apt-get update (simulato)",
          fn: async (append) => {
            await sleep(700);
            append("Lettura elenco dei pacchetti... Fatto");
          },
        },
        {
          label: `${action} ${appId} (simulato)`,
          fn: async (append) => {
            append(`preparo ${appId}...`);
            await sleep(1500);
            applyStateChange(appId, action);
            append("operazione completata (nessuna modifica reale al sistema)");
          },
        },
      ];
      const started = startPkgJob(appId, action, steps);
      return started.ok
        ? { ok: true, result: { jobId: started.jobId } }
        : { ok: false, error: started.error };
    },

    async restartService(appId) {
      return installedVersions.has(appId)
        ? { ok: true, result: null }
        : { ok: false, error: "l'app non è installata" };
    },
  };
}
