import { apiFetch } from "~/lib/api";

/** Legge un JSON dalle API, con un messaggio da mostrare se non riesce. */
export async function readJson<T>(
  path: string,
  signal?: AbortSignal,
): Promise<{ data: T | null; error: string | null }> {
  try {
    const response = await apiFetch(path, { signal });
    const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
    if (response.ok && body) return { data: body, error: null };
    return { data: null, error: body?.error ?? `lettura non riuscita (HTTP ${response.status})` };
  } catch {
    return { data: null, error: "server non raggiungibile" };
  }
}
