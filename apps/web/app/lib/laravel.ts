import { apiFetch } from "~/lib/api";

/** SiteLaravelQueue in @nyra/protocol; un numero è null mentre lo si scrive. */
export type LaravelQueue = {
  enabled: boolean;
  mode: "demand" | "always";
  queues: string;
  tries: number | null;
  timeout: number | null;
  memoryMb: number | null;
  maxJobs: number | null;
  maxTime: number | null;
};

/** SiteLaravelResult in @nyra/protocol. */
export type LaravelData = {
  problem: string | null;
  path: string | null;
  version: string | null;
  phpVersion: string | null;
  env: { exists: boolean; name: string; debug: boolean; key: boolean; queueConnection: string };
  configCached: boolean;
  maintenance: { supported: boolean; enabled: boolean; secret: string | null };
  horizon: boolean;
  assets: { install: string; build: string; installed: boolean } | null;
  scheduler: { enabled: boolean; active: boolean; lastRunAt: string | null };
  queue: LaravelQueue & {
    state: "stopped" | "waiting" | "running" | "failed";
    memoryBytes: number | null;
  };
  jobId: string | null;
};

export type LaravelCommand = { name: string; description: string; usage: string };
export type LaravelEnv = { exists: boolean; content: string; revision: string };
export type LaravelFailed = {
  pending: Array<{ queue: string; size: number }>;
  total: number;
  jobs: Array<{
    id: string;
    name: string;
    connection: string;
    queue: string;
    failedAt: string;
    error: string;
  }>;
};

export async function readLaravel<T>(
  what: string,
  domain: string,
  options: Record<string, string> = {},
): Promise<{ data: T | null; error: string | null }> {
  try {
    const query = new URLSearchParams({ domain, ...options });
    const response = await apiFetch(`/api/sites/laravel/${what}?${query.toString()}`);
    const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
    if (response.ok && body) return { data: body, error: null };
    return { data: null, error: body?.error ?? `HTTP ${response.status}` };
  } catch {
    return { data: null, error: "server non raggiungibile" };
  }
}

/** La scheda serve anche a spegnere ciò che resta di un progetto tolto. */
export const laravelFound = (data: LaravelData) =>
  data.problem === null && (data.path !== null || data.scheduler.enabled || data.queue.enabled);

export function laravelWarnings(data: LaravelData): string[] {
  const { env } = data;
  const out: string[] = [];
  if (data.version === null) {
    out.push("Mancano le dipendenze: installale dalla scheda Composer o con un deploy.");
  }
  if (!env.exists) out.push("Manca il file .env: crealo qui sotto.");
  else if (!env.key) out.push("In .env manca APP_KEY: esegui key:generate.");
  if (env.debug) {
    out.push(
      "APP_DEBUG è attivo: a ogni errore i visitatori vedono codice e configurazione. Su un sito pubblico mettilo a false.",
    );
  }
  return out;
}

export const numberOrNull = (text: string) => (/^\d+$/.test(text.trim()) ? Number(text) : null);

/** Perché le impostazioni non vanno bene, o null. I limiti sono quelli dello schema. */
export function queueProblem(queue: LaravelQueue): string | null {
  if (!/^([A-Za-z0-9_][A-Za-z0-9_.:-]*(,[A-Za-z0-9_][A-Za-z0-9_.:-]*)*)?$/.test(queue.queues)) {
    return "I nomi delle code vanno separati da virgole, senza spazi.";
  }
  if (queue.tries === null || queue.tries > 1000) return "I tentativi vanno da 0 a 1000.";
  if (queue.timeout === null || queue.timeout > 86_400) return "La durata va da 0 a 86400 secondi.";
  if (queue.memoryMb === null || queue.memoryMb < 32 || queue.memoryMb > 65_536) {
    return "La memoria va da 32 a 65536 MB.";
  }
  if (queue.maxJobs !== null && (queue.maxJobs < 1 || queue.maxJobs > 1_000_000)) {
    return "I job prima di ripartire vanno da 1 a 1000000.";
  }
  if (queue.maxTime !== null && (queue.maxTime < 1 || queue.maxTime > 604_800)) {
    return "I secondi prima di ripartire vanno da 1 a 604800.";
  }
  return null;
}
