import type { Remote } from "~/components/backup-remote";
import { apiFetch } from "~/lib/api";
import { loadSites, type Site } from "~/lib/sites";

// Tipi speculari a @nyra/protocol (db.ts), come nelle altre pagine.
export type Backup = {
  id: string;
  instanceId: string;
  engine: string;
  series: string;
  database: string | null;
  sizeBytes: number;
  createdAt: string;
  origin: "manual" | "scheduled" | "restore" | "delete" | "wordpress";
  /** su questo server */
  local: boolean;
  /** fuori, secondo l'ultimo elenco letto */
  remote: boolean;
};

export type Schedule = {
  instanceId: string;
  enabled: boolean;
  hour: number;
  keep: number;
  lastSuccess: string | null;
  lastAttempt: string | null;
  lastError: string | null;
};

/** Ciò di cui si fa il backup: un'istanza database o i file di un sito. */
export type BackupSource = {
  engine: string;
  /** "mysql@8.4" o "files@example.com" */
  appId: string;
  name: string;
  ok: boolean;
  error: string | null;
  databases: { name: string; system: boolean }[];
  /** Nella pagina di un sito: il solo database che gli interessa. */
  database?: string;
};

export const FILES = "files";

export type BackupData = {
  backups: Backup[];
  schedules: Schedule[];
  timeZone: string;
  remote: Remote | null;
  sources: BackupSource[];
  error: string | null;
};

export const ORIGINS: Record<Backup["origin"], string> = {
  manual: "manuale",
  scheduled: "pianificato",
  restore: "prima di un ripristino",
  delete: "prima dell'eliminazione",
  wordpress: "punto di ripristino di WordPress",
};

export const formatTime = (date: string) =>
  new Date(date).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });

export const siteSource = (domain: string): BackupSource => ({
  engine: FILES,
  appId: `${FILES}@${domain}`,
  name: `File di ${domain}`,
  ok: true,
  error: null,
  databases: [],
});

/** I file di un reverse proxy non li serve nessuno. */
export const hasFiles = (site: Site) => site.kind !== "proxy";

async function read<T>(path: string): Promise<T> {
  const response = await apiFetch(path);
  const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
  if (!response.ok || !body) {
    throw new Error(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
  }
  return body;
}

export async function loadBackups(): Promise<BackupData> {
  try {
    const [list, databases, { sites }] = await Promise.all([
      read<Omit<BackupData, "sources" | "error">>("/api/db/backups"),
      read<{ instances: Array<BackupSource & { managed: boolean }> }>("/api/db/instances"),
      loadSites(),
    ]);
    return {
      ...list,
      sources: [
        ...sites.filter(hasFiles).map((site) => siteSource(site.domain)),
        ...databases.instances.filter((instance) => instance.managed),
      ],
      error: null,
    };
  } catch (error) {
    return {
      backups: [],
      schedules: [],
      timeZone: "",
      remote: null,
      sources: [],
      error: error instanceof Error ? error.message : "server non raggiungibile",
    };
  }
}
