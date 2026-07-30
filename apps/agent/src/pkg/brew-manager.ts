import { existsSync } from "node:fs";
import {
  APP_CATALOG,
  type AppCatalogEntry,
  type AppId,
  type AppStatus,
  type ServiceState,
} from "@nyra/protocol";
import { query } from "./exec.js";
import { startPkgJob, type JobStep } from "../jobs.js";
import type { PackageManager } from "./manager.js";

export function findBrewBinary(): string | null {
  for (const candidate of ["/opt/homebrew/bin/brew", "/usr/local/bin/brew"]) {
    if (existsSync(candidate)) {
      return candidate;
    }
  }
  return null;
}

/** Il tap di Shivam Mathur pubblica tutte le versioni PHP correnti e passate:
 * è lo standard de facto per il multi-PHP via Homebrew. */
const PHP_TAP = "shivammathur/php";

type BrewRecipe = {
  /** Nome corto della formula, usato per query, upgrade e uninstall. */
  formula: string;
  /** Nome usato per l'install (qualificato dal tap quando serve). */
  installName: string;
  tap: string | null;
  /** Nome della voce in `brew services` (di norma coincide con la formula). */
  serviceName: string;
};

function phpBrewRecipe(version: string): BrewRecipe {
  return {
    formula: `php@${version}`,
    installName: `${PHP_TAP}/php@${version}`,
    tap: PHP_TAP,
    serviceName: `php@${version}`,
  };
}

/** null = nessuna formula Homebrew: l'app risulta non disponibile su macOS. */
const BREW_RECIPES: Record<AppId, BrewRecipe | null> = {
  nginx: { formula: "nginx", installName: "nginx", tap: null, serviceName: "nginx" },
  apache: { formula: "httpd", installName: "httpd", tap: null, serviceName: "httpd" },
  openlitespeed: null,
  "php8.1": phpBrewRecipe("8.1"),
  "php8.2": phpBrewRecipe("8.2"),
  "php8.3": phpBrewRecipe("8.3"),
  "php8.4": phpBrewRecipe("8.4"),
  "mysql8.0": {
    formula: "mysql@8.0",
    installName: "mysql@8.0",
    tap: null,
    serviceName: "mysql@8.0",
  },
  "mysql8.4": {
    formula: "mysql@8.4",
    installName: "mysql@8.4",
    tap: null,
    serviceName: "mysql@8.4",
  },
  "mariadb10.11": {
    formula: "mariadb@10.11",
    installName: "mariadb@10.11",
    tap: null,
    serviceName: "mariadb@10.11",
  },
  "mariadb11.4": {
    formula: "mariadb@11.4",
    installName: "mariadb@11.4",
    tap: null,
    serviceName: "mariadb@11.4",
  },
  // homebrew-core non ha una formula mariadb@11.8: "mariadb" segue l'ultima
  // serie stabile, che oggi è la 11.8.
  "mariadb11.8": { formula: "mariadb", installName: "mariadb", tap: null, serviceName: "mariadb" },
  redis: { formula: "redis", installName: "redis", tap: null, serviceName: "redis" },
  "mongodb7.0": {
    formula: "mongodb-community@7.0",
    installName: "mongodb/brew/mongodb-community@7.0",
    tap: "mongodb/brew",
    serviceName: "mongodb-community@7.0",
  },
  "mongodb8.0": {
    formula: "mongodb-community@8.0",
    installName: "mongodb/brew/mongodb-community@8.0",
    tap: "mongodb/brew",
    serviceName: "mongodb-community@8.0",
  },
};

const BREW_ENV = {
  HOMEBREW_NO_AUTO_UPDATE: "1",
  HOMEBREW_NO_ENV_HINTS: "1",
  HOMEBREW_NO_INSTALL_CLEANUP: "1",
};

function mapBrewServiceStatus(status: string | undefined): ServiceState {
  switch (status) {
    case "started":
    case "scheduled":
      return "active";
    case "error":
      return "failed";
    case "none":
    case "stopped":
      return "inactive";
    default:
      return "unknown";
  }
}

function unavailableStatus(entry: AppCatalogEntry): AppStatus {
  return {
    id: entry.id,
    available: false,
    installed: false,
    installedVersion: null,
    candidateVersion: null,
    updateAvailable: false,
    serviceState: null,
  };
}

export function createBrewPackageManager(brew: string): PackageManager {
  const services = async (): Promise<Map<string, string>> => {
    const result = await query(brew, ["services", "list", "--json"]);
    const map = new Map<string, string>();
    if (result.code !== 0) return map;
    try {
      const parsed = JSON.parse(result.stdout) as Array<{ name?: string; status?: string }>;
      for (const item of parsed) {
        if (item.name && item.status) map.set(item.name, item.status);
      }
    } catch {
      // output inatteso: gli stati dei servizi resteranno "unknown"
    }
    return map;
  };

  const appStatus = async (
    entry: AppCatalogEntry,
    serviceMap: Map<string, string>,
  ): Promise<AppStatus> => {
    const recipe = BREW_RECIPES[entry.id];
    if (!recipe) return unavailableStatus(entry);

    const listed = await query(brew, ["list", "--versions", recipe.formula]);
    const installed = listed.code === 0 && listed.stdout.trim().length > 0;
    // "php@8.2 8.2.27 8.2.29" con più keg installati: l'ultimo è il più recente
    const installedVersion = installed
      ? (listed.stdout.trim().split(/\s+/).at(-1) ?? null)
      : null;

    // la versione candidata richiede che la formula sia nota (tap incluso):
    // per le app non ancora installate da tap assenti resta semplicemente null
    const info = await query(brew, ["info", "--json=v2", recipe.formula]);
    let candidateVersion: string | null = null;
    if (info.code === 0) {
      try {
        const parsed = JSON.parse(info.stdout) as {
          formulae?: Array<{ versions?: { stable?: string } }>;
        };
        candidateVersion = parsed.formulae?.[0]?.versions?.stable ?? null;
      } catch {
        candidateVersion = null;
      }
    }

    // le versioni brew locali portano suffissi di revisione ("1.29.3_1"):
    // startsWith evita falsi "aggiornamento disponibile"
    const updateAvailable =
      installed &&
      installedVersion !== null &&
      candidateVersion !== null &&
      !installedVersion.startsWith(candidateVersion);

    return {
      id: entry.id,
      available: true,
      installed,
      installedVersion,
      candidateVersion,
      updateAvailable,
      serviceState: installed ? mapBrewServiceStatus(serviceMap.get(recipe.serviceName)) : null,
    };
  };

  return {
    async status() {
      const serviceMap = await services();
      const apps = await Promise.all(APP_CATALOG.map((entry) => appStatus(entry, serviceMap)));
      return {
        ok: true,
        result: {
          supported: true,
          platformMessage:
            "macOS con Homebrew: installazioni reali per sviluppo (i servizi girano via brew services / launchd)",
          apps,
        },
      };
    },

    async apply(operation) {
      const { appId, action } = operation.payload;
      const recipe = BREW_RECIPES[appId];
      if (!recipe) {
        return { ok: false, error: "questa app non è disponibile via Homebrew" };
      }

      const steps: JobStep[] = [];
      switch (action) {
        case "install":
          if (recipe.tap) {
            steps.push({
              label: `brew tap ${recipe.tap}`,
              binary: brew,
              args: ["tap", recipe.tap],
              env: BREW_ENV,
            });
          }
          steps.push(
            {
              label: `brew install ${recipe.installName}`,
              binary: brew,
              args: ["install", recipe.installName],
              env: BREW_ENV,
            },
            {
              label: `brew services start ${recipe.serviceName}`,
              binary: brew,
              args: ["services", "start", recipe.serviceName],
              env: BREW_ENV,
              allowFailure: true,
            },
          );
          break;
        case "upgrade":
          steps.push({
            label: `brew upgrade ${recipe.formula}`,
            binary: brew,
            args: ["upgrade", recipe.formula],
            env: BREW_ENV,
          });
          break;
        case "remove":
          steps.push(
            {
              label: `brew services stop ${recipe.serviceName}`,
              binary: brew,
              args: ["services", "stop", recipe.serviceName],
              env: BREW_ENV,
              allowFailure: true,
            },
            {
              label: `brew uninstall ${recipe.formula}`,
              binary: brew,
              args: ["uninstall", recipe.formula],
              env: BREW_ENV,
            },
          );
          break;
      }

      const started = startPkgJob(appId, action, steps);
      return started.ok
        ? { ok: true, result: { jobId: started.jobId } }
        : { ok: false, error: started.error };
    },

    async restartService(appId) {
      const recipe = BREW_RECIPES[appId];
      if (!recipe) {
        return { ok: false, error: "questa app non è disponibile via Homebrew" };
      }
      const result = await query(brew, ["services", "restart", recipe.serviceName]);
      return result.code === 0
        ? { ok: true, result: null }
        : {
            ok: false,
            error: result.stderr.trim() || `brew services è uscito con codice ${result.code}`,
          };
    },
  };
}
