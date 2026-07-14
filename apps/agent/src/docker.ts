import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import type {
  ComposeListResult,
  ComposeReadResult,
  DockerComposeActionOperation,
  DockerComposeDeleteOperation,
  DockerComposeListOperation,
  DockerComposeReadOperation,
  DockerComposeWriteOperation,
  DockerContainerActionOperation,
  DockerContainerListOperation,
  DockerContainerListResult,
  DockerContainerLogsOperation,
  DockerContainerLogsResult,
  DockerImageListOperation,
  DockerImageListResult,
  DockerImagePullOperation,
  DockerImageRemoveOperation,
  DockerInfoOperation,
  DockerInfoResult,
  DockerJob,
  DockerJobOperation,
  DockerJobStartResult,
  DockerNetworkCreateOperation,
  DockerNetworkListOperation,
  DockerNetworkListResult,
  DockerNetworkRemoveOperation,
  DockerStatsOperation,
  DockerStatsResult,
  DockerVolumeCreateOperation,
  DockerVolumeListOperation,
  DockerVolumeListResult,
  DockerVolumeRemoveOperation,
} from "@nyra/protocol";
import type { AdapterOutcome } from "./adapters/agent-adapter.js";
import { query } from "./pkg/exec.js";
import { dockerJobs, startDockerJob, type JobStep } from "./jobs.js";

/** I progetti compose gestiti dal pannello vivono qui: una directory per
 * progetto con dentro docker-compose.yml. Il nome (già validato dallo schema:
 * niente separatori) è sia directory che project name di docker compose. */
const COMPOSE_ROOT =
  process.env.NYRA_COMPOSE_ROOT ??
  (process.platform === "linux"
    ? "/var/lib/nyra/compose"
    : join(homedir(), ".nyra", "compose"));

const COMPOSE_FILE = "docker-compose.yml";

function composeFilePath(name: string): string {
  return join(COMPOSE_ROOT, name, COMPOSE_FILE);
}

function dockerUnavailableError(stderr: string): string {
  if (stderr.includes("ENOENT")) {
    return "Docker non risulta installato (binario docker non trovato)";
  }
  return stderr.trim() || "il daemon Docker non risponde";
}

/** Molti comandi docker emettono un oggetto JSON per riga con --format json. */
function parseJsonLines(stdout: string): Array<Record<string, unknown>> {
  const items: Array<Record<string, unknown>> = [];
  for (const line of stdout.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    try {
      const parsed = JSON.parse(trimmed) as unknown;
      if (typeof parsed === "object" && parsed !== null) {
        items.push(parsed as Record<string, unknown>);
      }
    } catch {
      // riga non-JSON (warning del CLI): la si ignora
    }
  }
  return items;
}

function str(value: unknown): string {
  return typeof value === "string" ? value : "";
}

async function docker(args: string[]): Promise<{ code: number; stdout: string; stderr: string }> {
  return query("docker", args);
}

export const dockerAdapterMethods = {
  async dockerInfo(_operation: DockerInfoOperation): Promise<AdapterOutcome<DockerInfoResult>> {
    const version = await docker(["version", "--format", "{{json .}}"]);
    if (version.code !== 0 && version.stderr.includes("ENOENT")) {
      return {
        ok: true,
        result: {
          installed: false,
          daemonRunning: false,
          version: null,
          composeAvailable: false,
          message: "Docker non risulta installato su questo sistema",
          registries: [],
        },
      };
    }
    let clientVersion: string | null = null;
    let serverVersion: string | null = null;
    try {
      const parsed = JSON.parse(version.stdout) as {
        Client?: { Version?: string };
        Server?: { Version?: string } | null;
      };
      clientVersion = parsed.Client?.Version ?? null;
      serverVersion = parsed.Server?.Version ?? null;
    } catch {
      // niente JSON: si riportano solo i flag
    }
    const daemonRunning = version.code === 0 && serverVersion !== null;
    const compose = await docker(["compose", "version", "--short"]);

    // I registry configurati (index config) escono da `docker info`; il
    // daemon deve essere attivo, altrimenti la lista resta vuota.
    let registries: string[] = [];
    if (daemonRunning) {
      const info = await docker([
        "info",
        "--format",
        "{{json .RegistryConfig.IndexConfigs}}",
      ]);
      if (info.code === 0) {
        try {
          const parsed = JSON.parse(info.stdout) as Record<string, unknown> | null;
          if (parsed && typeof parsed === "object") {
            registries = Object.keys(parsed).sort();
          }
        } catch {
          // output inatteso: nessun registry riportato
        }
      }
    }

    return {
      ok: true,
      result: {
        installed: true,
        daemonRunning,
        version: serverVersion ?? clientVersion,
        composeAvailable: compose.code === 0,
        message: daemonRunning
          ? null
          : "Docker è installato ma il daemon non è in esecuzione",
        registries,
      },
    };
  },

  async dockerContainerList(
    _operation: DockerContainerListOperation,
  ): Promise<AdapterOutcome<DockerContainerListResult>> {
    const result = await docker(["ps", "-a", "--no-trunc", "--format", "{{json .}}"]);
    if (result.code !== 0) {
      return { ok: false, error: dockerUnavailableError(result.stderr) };
    }
    const containers = parseJsonLines(result.stdout).map((item) => ({
      id: str(item.ID).slice(0, 12),
      name: str(item.Names),
      image: str(item.Image),
      state: str(item.State),
      status: str(item.Status),
      ports: str(item.Ports),
      createdAt: str(item.CreatedAt),
    }));
    return { ok: true, result: { containers } };
  },

  async dockerContainerAction(
    operation: DockerContainerActionOperation,
  ): Promise<AdapterOutcome<null>> {
    const { id, action } = operation.payload;
    // rm -f: la UI chiede conferma, e un container in esecuzione va comunque
    // fermato per essere rimosso
    const args = action === "remove" ? ["rm", "-f", id] : [action, id];
    const result = await docker(args);
    return result.code === 0
      ? { ok: true, result: null }
      : { ok: false, error: dockerUnavailableError(result.stderr) };
  },

  async dockerContainerLogs(
    operation: DockerContainerLogsOperation,
  ): Promise<AdapterOutcome<DockerContainerLogsResult>> {
    const { id, tail } = operation.payload;
    const result = await docker(["logs", "--tail", String(tail), id]);
    if (result.code !== 0) {
      return { ok: false, error: dockerUnavailableError(result.stderr) };
    }
    // i log del container escono sia su stdout che su stderr
    return { ok: true, result: { logs: `${result.stdout}${result.stderr}` } };
  },

  async dockerImageList(
    _operation: DockerImageListOperation,
  ): Promise<AdapterOutcome<DockerImageListResult>> {
    const result = await docker(["images", "--format", "{{json .}}"]);
    if (result.code !== 0) {
      return { ok: false, error: dockerUnavailableError(result.stderr) };
    }
    const images = parseJsonLines(result.stdout).map((item) => ({
      id: str(item.ID),
      repository: str(item.Repository),
      tag: str(item.Tag),
      size: str(item.Size),
      createdSince: str(item.CreatedSince),
    }));
    return { ok: true, result: { images } };
  },

  async dockerImagePull(
    operation: DockerImagePullOperation,
  ): Promise<AdapterOutcome<DockerJobStartResult>> {
    const { reference } = operation.payload;
    const started = startDockerJob("image.pull", reference, [
      { label: `docker pull ${reference}`, binary: "docker", args: ["pull", reference] },
    ]);
    return started.ok
      ? { ok: true, result: { jobId: started.jobId } }
      : { ok: false, error: started.error };
  },

  async dockerImageRemove(
    operation: DockerImageRemoveOperation,
  ): Promise<AdapterOutcome<null>> {
    const result = await docker(["rmi", operation.payload.reference]);
    return result.code === 0
      ? { ok: true, result: null }
      : { ok: false, error: dockerUnavailableError(result.stderr) };
  },

  async dockerVolumeList(
    _operation: DockerVolumeListOperation,
  ): Promise<AdapterOutcome<DockerVolumeListResult>> {
    const result = await docker(["volume", "ls", "--format", "{{json .}}"]);
    if (result.code !== 0) {
      return { ok: false, error: dockerUnavailableError(result.stderr) };
    }
    const volumes = parseJsonLines(result.stdout).map((item) => ({
      name: str(item.Name),
      driver: str(item.Driver),
      mountpoint: str(item.Mountpoint),
    }));
    return { ok: true, result: { volumes } };
  },

  async dockerVolumeCreate(
    operation: DockerVolumeCreateOperation,
  ): Promise<AdapterOutcome<null>> {
    const result = await docker(["volume", "create", operation.payload.name]);
    return result.code === 0
      ? { ok: true, result: null }
      : { ok: false, error: dockerUnavailableError(result.stderr) };
  },

  async dockerVolumeRemove(
    operation: DockerVolumeRemoveOperation,
  ): Promise<AdapterOutcome<null>> {
    const result = await docker(["volume", "rm", operation.payload.name]);
    return result.code === 0
      ? { ok: true, result: null }
      : { ok: false, error: dockerUnavailableError(result.stderr) };
  },

  async dockerNetworkList(
    _operation: DockerNetworkListOperation,
  ): Promise<AdapterOutcome<DockerNetworkListResult>> {
    const result = await docker(["network", "ls", "--format", "{{json .}}"]);
    if (result.code !== 0) {
      return { ok: false, error: dockerUnavailableError(result.stderr) };
    }
    const networks = parseJsonLines(result.stdout).map((item) => {
      const name = str(item.Name);
      return {
        id: str(item.ID),
        name,
        driver: str(item.Driver),
        scope: str(item.Scope),
        builtin: name === "bridge" || name === "host" || name === "none",
      };
    });
    return { ok: true, result: { networks } };
  },

  async dockerNetworkCreate(
    operation: DockerNetworkCreateOperation,
  ): Promise<AdapterOutcome<null>> {
    const result = await docker(["network", "create", operation.payload.name]);
    return result.code === 0
      ? { ok: true, result: null }
      : { ok: false, error: dockerUnavailableError(result.stderr) };
  },

  async dockerNetworkRemove(
    operation: DockerNetworkRemoveOperation,
  ): Promise<AdapterOutcome<null>> {
    // docker rifiuta comunque le reti predefinite, ma il messaggio nostro è più chiaro
    if (["bridge", "host", "none"].includes(operation.payload.name)) {
      return { ok: false, error: "le reti predefinite non possono essere rimosse" };
    }
    const result = await docker(["network", "rm", operation.payload.name]);
    return result.code === 0
      ? { ok: true, result: null }
      : { ok: false, error: dockerUnavailableError(result.stderr) };
  },

  async dockerStats(
    _operation: DockerStatsOperation,
  ): Promise<AdapterOutcome<DockerStatsResult>> {
    // --no-stream: un solo campionamento; compaiono solo i container in esecuzione
    const result = await docker(["stats", "--no-stream", "--format", "{{json .}}"]);
    if (result.code !== 0) {
      return { ok: false, error: dockerUnavailableError(result.stderr) };
    }
    const stats = parseJsonLines(result.stdout).map((item) => ({
      id: str(item.ID).slice(0, 12),
      name: str(item.Name),
      cpuPercent: str(item.CPUPerc),
      memUsage: str(item.MemUsage),
      memPercent: str(item.MemPerc),
    }));
    return { ok: true, result: { stats } };
  },

  async dockerComposeList(
    _operation: DockerComposeListOperation,
  ): Promise<AdapterOutcome<ComposeListResult>> {
    mkdirSync(COMPOSE_ROOT, { recursive: true });
    const names = readdirSync(COMPOSE_ROOT, { withFileTypes: true })
      .filter((entry) => entry.isDirectory() && existsSync(composeFilePath(entry.name)))
      .map((entry) => entry.name)
      .sort();

    // `docker compose ls` conosce solo i progetti attivi: per gli altri lo
    // stato è "inattivo". Se docker non c'è, la lista su disco resta valida.
    const statuses = new Map<string, string>();
    const ls = await docker(["compose", "ls", "--all", "--format", "json"]);
    if (ls.code === 0) {
      try {
        const parsed = JSON.parse(ls.stdout) as Array<{ Name?: string; Status?: string }>;
        for (const item of parsed) {
          if (item.Name && item.Status) statuses.set(item.Name, item.Status);
        }
      } catch {
        // output inatteso: tutti i progetti risulteranno "inattivo"
      }
    }

    return {
      ok: true,
      result: {
        projects: names.map((name) => ({
          name,
          status: statuses.get(name) ?? "inattivo",
        })),
      },
    };
  },

  async dockerComposeRead(
    operation: DockerComposeReadOperation,
  ): Promise<AdapterOutcome<ComposeReadResult>> {
    const file = composeFilePath(operation.payload.name);
    if (!existsSync(file)) {
      return { ok: false, error: "progetto compose non trovato" };
    }
    return { ok: true, result: { content: readFileSync(file, "utf8") } };
  },

  async dockerComposeWrite(
    operation: DockerComposeWriteOperation,
  ): Promise<AdapterOutcome<null>> {
    const { name, content } = operation.payload;
    mkdirSync(join(COMPOSE_ROOT, name), { recursive: true });
    writeFileSync(composeFilePath(name), content, "utf8");
    return { ok: true, result: null };
  },

  async dockerComposeDelete(
    operation: DockerComposeDeleteOperation,
  ): Promise<AdapterOutcome<null>> {
    const { name } = operation.payload;
    const dir = join(COMPOSE_ROOT, name);
    if (!existsSync(composeFilePath(name))) {
      return { ok: false, error: "progetto compose non trovato" };
    }
    const ls = await docker(["compose", "ls", "--format", "json"]);
    if (ls.code === 0) {
      try {
        const parsed = JSON.parse(ls.stdout) as Array<{ Name?: string }>;
        if (parsed.some((item) => item.Name === name)) {
          return {
            ok: false,
            error: "il progetto è in esecuzione: esegui prima \"down\"",
          };
        }
      } catch {
        // output inatteso: si procede con la sola cancellazione su disco
      }
    }
    rmSync(dir, { recursive: true, force: true });
    return { ok: true, result: null };
  },

  async dockerComposeAction(
    operation: DockerComposeActionOperation,
  ): Promise<AdapterOutcome<DockerJobStartResult>> {
    const { name, action } = operation.payload;
    const file = composeFilePath(name);
    if (!existsSync(file)) {
      return { ok: false, error: "progetto compose non trovato" };
    }
    const base = ["compose", "-p", name, "-f", file];
    const argsByAction: Record<typeof action, string[]> = {
      up: [...base, "up", "-d"],
      down: [...base, "down"],
      restart: [...base, "restart"],
      pull: [...base, "pull"],
    };
    const step: JobStep = {
      label: `docker compose ${action} (${name})`,
      binary: "docker",
      args: argsByAction[action],
    };
    const started = startDockerJob(`compose.${action}`, name, [step]);
    return started.ok
      ? { ok: true, result: { jobId: started.jobId } }
      : { ok: false, error: started.error };
  },

  async dockerJob(operation: DockerJobOperation): Promise<AdapterOutcome<DockerJob>> {
    const job = dockerJobs.get(operation.payload.jobId);
    if (!job) {
      return { ok: false, error: "job non trovato (potrebbe essere scaduto)" };
    }
    return { ok: true, result: job };
  },
};
