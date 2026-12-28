import { apiFetch } from "~/lib/api";

/** FsJob in @nyra/protocol. */
export type FileJob = {
  id: string;
  state: "running" | "success" | "error";
  log: string;
  error: string | null;
  conflicts: string[];
  conflictCount: number;
};

/** Ciò che l'agent sa estrarre. Il formato lo riconosce dal contenuto: qui si
 * decide solo quando proporlo. */
export const isArchive = (name: string) =>
  /\.(zip|7z|rar|tar|tgz|tbz2?|txz|tzst|gz|bz2|xz|zst)$/i.test(name);

/** Avvia un'operazione del file manager; con un errore lancia il suo messaggio. */
export async function startFileJob(action: string, payload: object): Promise<string | null> {
  const response = await apiFetch(`/api/files/${action}`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(payload),
  }).catch(() => {
    throw new Error("server non raggiungibile");
  });
  const body = (await response.json().catch(() => null)) as { jobId?: string | null; error?: string } | null;
  if (!response.ok) throw new Error(body?.error ?? `operazione fallita (HTTP ${response.status})`);
  return body?.jobId ?? null;
}

/** Aspetta la fine di un job senza mostrarne il log. */
export async function waitFileJob(jobId: string): Promise<void> {
  for (let failures = 0; ; ) {
    const response = await apiFetch(`/api/files/job/${encodeURIComponent(jobId)}`).catch(() => null);
    if (response?.ok) {
      failures = 0;
      const job = (await response.json()) as FileJob;
      if (job.state === "error") throw new Error(job.error ?? "operazione fallita");
      if (job.state === "success") return;
    } else if (++failures === 10) {
      throw new Error("non riesco a sapere com'è finita: aggiorna la pagina");
    }
    await new Promise((resolve) => setTimeout(resolve, failures > 0 ? 1000 : 300));
  }
}
