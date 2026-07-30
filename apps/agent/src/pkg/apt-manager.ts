import {
  APP_CATALOG,
  ServiceState,
  type AppCatalogEntry,
  type AppStatus,
} from "@nyra/protocol";
import { query } from "./exec.js";
import { startPkgJob, type JobStep } from "../jobs.js";
import { aptRecipeFor, readOsRelease, type OsRelease } from "./recipes.js";
import type { PackageManager } from "./manager.js";

/** Le versioni Debian possono portare un epoch ("1:11.4.5+maria~deb12"):
 * va scartato prima di confrontare col prefisso della recipe. */
function matchesVersionPrefix(version: string | null, prefix: string | undefined): boolean {
  if (!prefix) return true;
  return version !== null && version.replace(/^\d+:/, "").startsWith(prefix);
}

async function appStatus(entry: AppCatalogEntry, os: OsRelease): Promise<AppStatus> {
  const recipe = aptRecipeFor(entry.id);
  const { statusPackage } = recipe;

  const dpkg = await query("dpkg-query", [
    "-W",
    "-f",
    "${db:Status-Status}\t${Version}",
    statusPackage,
  ]);
  let installed = false;
  let installedVersion: string | null = null;
  if (dpkg.code === 0) {
    const [status, version] = dpkg.stdout.split("\t");
    if (status === "installed") {
      installed = true;
      installedVersion = version?.trim() || null;
    }
  }

  // Più voci di catalogo possono condividere lo stesso pacchetto (mariadb-server
  // per 10.11 e 11.4): la versione installata decide a quale voce appartiene.
  if (installed && !matchesVersionPrefix(installedVersion, recipe.versionPrefix)) {
    installed = false;
    installedVersion = null;
  }

  const policy = await query("apt-cache", ["policy", statusPackage]);
  const candidateMatch = policy.stdout.match(/Candidate:\s*(\S+)/);
  const rawCandidate = candidateMatch?.[1] ?? null;
  let candidateVersion = rawCandidate && rawCandidate !== "(none)" ? rawCandidate : null;
  // Il candidato apt riflette i repository configurati ora: se appartiene a
  // un'altra serie (es. 10.11 dai repo Debian per la voce 11.4) non è "questa"
  // versione — il repository giusto verrà aggiunto dai repoSteps all'install.
  if (!matchesVersionPrefix(candidateVersion, recipe.versionPrefix)) {
    candidateVersion = null;
  }

  let serviceState: AppStatus["serviceState"] = null;
  if (installed && entry.serviceName) {
    const active = await query("systemctl", ["is-active", entry.serviceName]);
    const parsed = ServiceState.safeParse(active.stdout.trim());
    serviceState = parsed.success ? parsed.data : "unknown";
  }

  // Senza candidato apt né repository da aggiungere (es. mysql-server su
  // Debian) l'app non è installabile su questa distribuzione.
  const available =
    installed || candidateVersion !== null || recipe.repoSteps(os).length > 0;

  return {
    id: entry.id,
    available,
    installed,
    installedVersion,
    candidateVersion,
    updateAvailable:
      installed && candidateVersion !== null && candidateVersion !== installedVersion,
    serviceState,
  };
}

export const aptPackageManager: PackageManager = {
  async status() {
    const os = readOsRelease();
    const apps = await Promise.all(APP_CATALOG.map((entry) => appStatus(entry, os)));
    return { ok: true, result: { supported: true, platformMessage: null, apps } };
  },

  async apply(operation) {
    const { appId, action } = operation.payload;
    const recipe = aptRecipeFor(appId);
    const update: JobStep = {
      label: "apt-get update",
      binary: "apt-get",
      args: ["update"],
    };

    const steps: JobStep[] = [];
    switch (action) {
      case "install": {
        const pinned = recipe.packages.map((pkg) =>
          recipe.installVersionGlob ? `${pkg}=${recipe.installVersionGlob}` : pkg,
        );
        steps.push(...recipe.repoSteps(readOsRelease()), update, {
          label: `apt-get install ${pinned.join(" ")}`,
          binary: "apt-get",
          args: ["install", "-y", ...pinned],
        });
        break;
      }
      case "upgrade":
        steps.push(update, {
          label: `apt-get install --only-upgrade ${recipe.packages.join(" ")}`,
          binary: "apt-get",
          args: ["install", "--only-upgrade", "-y", ...recipe.packages],
        });
        break;
      case "remove":
        steps.push(
          {
            label: `apt-get remove ${recipe.packages.join(" ")}`,
            binary: "apt-get",
            args: ["remove", "-y", ...recipe.packages],
          },
          // le dipendenze trascinate dal pacchetto (es. mariadb-server-core)
          // resterebbero installate e in conflitto con le app alternative
          {
            label: "apt-get autoremove",
            binary: "apt-get",
            args: ["autoremove", "-y"],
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
    const entry = APP_CATALOG.find((candidate) => candidate.id === appId);
    if (!entry?.serviceName) {
      return { ok: false, error: "questa app non ha un servizio gestibile" };
    }
    const result = await query("systemctl", ["restart", entry.serviceName]);
    return result.code === 0
      ? { ok: true, result: null }
      : { ok: false, error: result.stderr.trim() || `systemctl è uscito con codice ${result.code}` };
  },
};
