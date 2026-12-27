import { useCallback, useEffect, useState } from "react";
import { apiFetch } from "~/lib/api";
import type { SiteDatabase } from "~/lib/sites";
import type { DbInstance } from "~/routes/database";

/** Le istanze si leggono dopo la pagina: interrogarle può richiedere tempo.
 * instances è null finché non arrivano. */
export function useDatabaseInstances() {
  const [instances, setInstances] = useState<DbInstance[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const reload = useCallback(async () => {
    try {
      const response = await apiFetch("/api/db/instances");
      const body = (await response.json().catch(() => null)) as
        | { instances?: DbInstance[]; error?: string }
        | null;
      if (response.ok && body?.instances) {
        setInstances(body.instances);
        setError(null);
      } else {
        setError(body?.error ?? `impossibile leggere i database (HTTP ${response.status})`);
      }
    } catch {
      setError("server non raggiungibile");
    }
  }, []);
  useEffect(() => void reload(), [reload]);
  return { instances, error, reload };
}

/** Quelle in cui Nyra può creare database: in Redis non hanno un nome. */
export const usableInstances = (instances: DbInstance[]) =>
  instances.filter((item) => item.managed && item.ok && item.engine !== "redis");

/** I database che si possono collegare a un sito, tranne quelli già presi. */
export function linkableDatabases(
  instances: DbInstance[],
  taken: SiteDatabase[],
): Array<SiteDatabase & { instanceName: string }> {
  return usableInstances(instances).flatMap((instance) =>
    instance.databases
      .filter(
        (database) =>
          !database.system &&
          !taken.some((item) => item.instanceId === instance.appId && item.name === database.name),
      )
      .map((database) => ({
        instanceId: instance.appId,
        name: database.name,
        instanceName: instance.name,
      })),
  );
}

const sameName = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

/** Il nome è già di un database o di un utente dell'istanza. */
export const nameTaken = (instance: DbInstance, name: string) =>
  [...instance.databases, ...instance.users].some((item) => sameName(item.name, name));

/** "miosito.it" → "miosito_it", poi "miosito_it_2": libero sia come database
 * sia come utente, che ha al massimo 32 caratteri. */
export function suggestDatabaseName(
  domain: string,
  instance: DbInstance,
  others: string[] = [],
): string {
  const base = domain.replace(/[^a-z0-9]+/g, "_").slice(0, 28);
  if (base === "") return "";
  for (let number = 1; ; number++) {
    const name = number === 1 ? base : `${base}_${number}`;
    if (!nameTaken(instance, name) && !others.some((item) => sameName(item, name))) return name;
  }
}

/** Aspetta un'operazione sui database; restituisce l'errore, null se è riuscita. */
export async function waitJob(jobId: string): Promise<string | null> {
  for (let failures = 0; failures < 10; ) {
    await new Promise((resolve) => setTimeout(resolve, 1000));
    try {
      const response = await apiFetch(`/api/stack/job/${encodeURIComponent(jobId)}`);
      if (!response.ok) throw new Error();
      const job = (await response.json()) as { state: string; error: string | null };
      if (job.state === "success") return null;
      if (job.state === "error") return job.error ?? "errore sconosciuto";
      failures = 0;
    } catch {
      failures++; // può essere un problema momentaneo di rete
    }
  }
  return "il server non risponde: l'operazione potrebbe essere ancora in corso";
}
