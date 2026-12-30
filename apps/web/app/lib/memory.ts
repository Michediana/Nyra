import { apiFetch } from "~/lib/api";

// Tipi speculari a @nyra/protocol (stack.ts), come nelle altre pagine.
export type MemoryLevel = "ok" | "tight" | "over";

export type MemoryItem = {
  id: string;
  name: string;
  app: string;
  series: string;
  /** presente per ciò che appartiene a un sito */
  domain: string | null;
  running: boolean;
  nowBytes: number | null;
  steadyBytes: number;
  peakBytes: number;
  parts: { label: string; steadyBytes: number; peakBytes: number }[];
  unlimited: string | null;
};

export type MemorySuggestion = {
  id: string;
  name: string;
  app: string;
  series: string;
  domain: string | null;
  key: string;
  label: string;
  current: string;
  value: string;
  unit: string;
  reason: string;
};

export type MemoryEstimate = {
  totalBytes: number;
  availableBytes: number;
  swapBytes: number;
  otherBytes: number;
  reserveBytes: number;
  nowBytes: number;
  steadyBytes: number;
  peakBytes: number;
  level: MemoryLevel;
  items: MemoryItem[];
  suggestions: MemorySuggestion[];
};

/** Con change risponde come se quelle impostazioni fossero già cambiate. */
export async function readMemory(
  change?: { app: string; series: string; values: Record<string, string> },
  signal?: AbortSignal,
): Promise<{ estimate: MemoryEstimate | null; error: string | null }> {
  try {
    const response = await apiFetch(
      "/api/stack/memory",
      change
        ? {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify(change),
            signal,
          }
        : { signal },
    );
    const body = (await response.json().catch(() => null)) as
      | (MemoryEstimate & { error?: string })
      | null;
    if (response.ok && body) return { estimate: body, error: null };
    return { estimate: null, error: body?.error ?? `lettura non riuscita (HTTP ${response.status})` };
  } catch {
    return { estimate: null, error: "server non raggiungibile" };
  }
}

export const LEVEL_TITLE: Record<MemoryLevel, string> = {
  ok: "La RAM basta, anche nel caso peggiore",
  tight: "La RAM basta per l'uso normale, non per il caso peggiore",
  over: "La RAM non basta per queste impostazioni",
};
