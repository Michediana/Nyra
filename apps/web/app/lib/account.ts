import { apiFetch } from "~/lib/api";

export type Session = {
  id: string;
  ip: string;
  userAgent: string;
  createdAt: number;
  expiresAt: number;
  current: boolean;
};

export type Login = {
  at: number;
  /** vuoto se l'utente non esiste */
  username: string;
  ip: string;
  userAgent: string;
  outcome: "ok" | "password" | "code" | "unknown" | "blocked";
};

export const LOGIN_OUTCOME: Record<Login["outcome"], string> = {
  ok: "Entrato",
  password: "Password sbagliata",
  code: "Codice 2FA sbagliato",
  unknown: "Username inesistente",
  blocked: "Bloccato: troppi tentativi",
};

/** Invia un JSON e restituisce la risposta, o un errore da mostrare. */
export async function send<T = unknown>(
  method: "POST" | "PUT",
  path: string,
  payload: object,
): Promise<{ data: T; error: null } | { data: null; error: string }> {
  try {
    const response = await apiFetch(path, {
      method,
      headers: { "content-type": "application/json" },
      body: JSON.stringify(payload),
    });
    const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
    if (response.ok && body) return { data: body, error: null };
    return { data: null, error: body?.error || `operazione fallita (HTTP ${response.status})` };
  } catch {
    return { data: null, error: "server non raggiungibile" };
  }
}

/** Browser e sistema, per riconoscere una sessione: l'user agent intero non dice nulla a chi legge. */
export function browserName(userAgent: string): string {
  const find = (names: [RegExp, string][]) => names.find(([test]) => test.test(userAgent))?.[1];
  // l'ordine conta: Edge e Opera contengono anche "Chrome", Chrome anche "Safari"
  const browser = find([
    [/Edg/, "Edge"],
    [/OPR\//, "Opera"],
    [/Firefox|FxiOS/, "Firefox"],
    [/Chrome|CriOS/, "Chrome"],
    [/Safari/, "Safari"],
  ]);
  const system = find([
    [/Android/, "Android"],
    [/iPhone|iPad/, "iOS"],
    [/Windows/, "Windows"],
    [/Mac OS X/, "macOS"],
    [/Linux/, "Linux"],
  ]);
  if (!browser) return userAgent.slice(0, 60) || "Sconosciuto";
  return system ? `${browser} su ${system}` : browser;
}
