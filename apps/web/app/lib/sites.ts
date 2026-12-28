import { apiFetch } from "~/lib/api";

// Tipi speculari a @nyra/protocol (sites.ts): duplicati qui per non
// trascinare zod nel bundle client, come nelle altre pagine.
export type SiteKind = "static" | "php" | "node" | "proxy";
/** "failed": l'app si è fermata e Nyra la sta riavviando. */
export type SiteAppState = "active" | "inactive" | "failed" | "unknown";
export type SiteEngine = "nginx" | "apache" | "openlitespeed";
export type SiteRewrite = "default" | "none" | "wordpress" | "prestashop" | "spa" | "html";
export type SiteSslMode = "none" | "letsencrypt" | "manual";

export type SiteSsl = {
  mode: SiteSslMode;
  certPath: string | null;
  keyPath: string | null;
  redirectHttp: boolean;
  letsencryptEmail: string | null;
};

export type SiteDatabase = { instanceId: string; name: string };

/** Ciò che si può modificare: il corpo di /api/sites/create e /api/sites/update. */
export type SiteSettings = {
  domain: string;
  aliases: string[];
  kind: SiteKind;
  phpVersion: string | null;
  proxyPort: number | null;
  nodeVersion: string | null;
  startCommand: string | null;
  engine: SiteEngine;
  /** Sottocartella esposta sul web; vuota se è il sito intero. */
  publicDir: string;
  rewrite: SiteRewrite;
  ssl: SiteSsl;
};

export type Site = SiteSettings & {
  certificateReady: boolean;
  certificateExpiresAt: string | null;
  /** L'ultimo rinnovo automatico non è riuscito. */
  certificateError: string | null;
  root: string;
  /** La document root nel file manager; null se non ci si arriva. */
  filesPath: string | null;
  databases: SiteDatabase[];
  enabled: boolean;
  appState: SiteAppState | null;
  createdAt: string;
};

/** Ciò che un sito può usare su questo server. */
export type SiteOptions = {
  phpVersions: string[];
  nodeVersions: string[];
  engines: SiteEngine[];
};

export type SiteList = SiteOptions & {
  supported: boolean;
  message: string | null;
  sites: Site[];
  error: string | null;
};

/** nginx riceve sempre le richieste; gli altri stanno dietro. */
export const ENGINES: Array<{ value: SiteEngine; label: string; hint: string }> = [
  {
    value: "nginx",
    label: "Solo nginx",
    hint: "Il più leggero. I file .htaccess vengono ignorati.",
  },
  {
    value: "apache",
    label: "nginx + Apache",
    hint: "Per i siti che usano i file .htaccess: le modifiche valgono subito.",
  },
  {
    value: "openlitespeed",
    label: "nginx + OpenLiteSpeed",
    hint: "Dei file .htaccess legge solo le regole di riscrittura, e solo all'avvio: dopo una modifica riavvialo dall'App Store.",
  },
];

const DOMAIN = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/;
const MAX_ALIASES = 10;

/** I domini scritti in un campo, senza doppioni: accetta anche un indirizzo
 * incollato dal browser. */
export function parseDomains(text: string): string[] {
  const domains = text
    .toLowerCase()
    .split(/[\s,]+/)
    .map((item) => item.replace(/^https?:\/\//, "").replace(/\/.*$/, ""))
    .filter((item) => item !== "");
  return [...new Set(domains)];
}

/** Cosa non va nei domini, con le stesse regole dell'agent; null se sono a posto. */
export function domainsProblem(domains: string[], aliases: string[]): string | null {
  const wrong = [...domains, ...aliases].find((item) => item.length > 253 || !DOMAIN.test(item));
  if (wrong) return `"${wrong}" non è un dominio valido: usa solo lettere senza accenti, numeri, - e punti.`;
  if (aliases.length > MAX_ALIASES) return `Oltre al principale puoi indicare al massimo ${MAX_ALIASES} domini.`;
  return null;
}

/** Cosa fa nginx con gli indirizzi che non sono un file, per tipo di sito. */
export const REWRITES: Partial<
  Record<SiteKind, Array<{ value: SiteRewrite; label: string; hint: string }>>
> = {
  php: [
    {
      value: "default",
      label: "Laravel, Symfony, Drupal, Joomla e simili",
      hint: "Gli indirizzi che non sono un file vanno a index.php. Va bene per quasi tutti i siti PHP.",
    },
    {
      value: "wordpress",
      label: "WordPress",
      hint: "Come sopra, e non esegue i file PHP finiti tra quelli caricati (wp-content/uploads).",
    },
    {
      value: "prestashop",
      label: "PrestaShop",
      hint: "Indirizzi di immagini, API e amministrazione; blocca le cartelle interne. La cartella dell'amministrazione deve iniziare con admin.",
    },
    {
      value: "none",
      label: "Nessuna",
      hint: "Si aprono solo i file che esistono, il resto dà errore 404.",
    },
  ],
  static: [
    {
      value: "default",
      label: "Nessuna",
      hint: "Si aprono solo i file che esistono, il resto dà errore 404.",
    },
    {
      value: "spa",
      label: "App a pagina singola (React, Vue, Angular)",
      hint: "Gli indirizzi che non sono un file aprono index.html.",
    },
    {
      value: "html",
      label: "Indirizzi senza .html (Astro, Next.js esportato)",
      hint: "/contatti apre contatti.html.",
    },
  ],
};

const PUBLIC_DIR = /^([A-Za-z0-9_-][A-Za-z0-9_.-]*(\/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*)?$/;

/** "/public/" → "public" */
export const cleanPublicDir = (text: string) =>
  text.trim().replace(/^(\.?\/)+/, "").replace(/\/+$/, "");

export const publicDirValid = (text: string) => {
  const dir = cleanPublicDir(text);
  return dir.length <= 255 && PUBLIC_DIR.test(dir);
};

/** OpenLiteSpeed non controlla dove porta la cartella pubblica: l'agent la rifiuta. */
export const publicDirAllowed = (engine: SiteEngine) => engine !== "openlitespeed";

/** Apache e OpenLiteSpeed servono file e PHP: le app hanno già il loro server. */
export function usesEngine(kind: SiteKind): boolean {
  return kind === "static" || kind === "php";
}

export function kindLabel(site: SiteSettings): string {
  if (site.kind === "php") return `PHP ${site.phpVersion}`;
  if (site.kind === "node") return `Node.js ${site.nodeVersion}`;
  if (site.kind === "proxy") return `Proxy → 127.0.0.1:${site.proxyPort}`;
  return "Statico";
}

export const siteUrl = (site: Site) => `${site.certificateReady ? "https" : "http"}://${site.domain}`;

/** Giorni interi alla scadenza, negativi se è passata; null se non si conosce. */
export function certificateDays(site: Site): number | null {
  if (site.certificateExpiresAt === null) return null;
  return Math.floor((Date.parse(site.certificateExpiresAt) - Date.now()) / 86_400_000);
}

/** Let's Encrypt si rinnova da sé un mese prima: con meno di 14 giorni
 * qualcosa non va. Gli altri certificati li rinnova chi li ha messi. */
export function certificateNeedsAttention(site: Site): boolean {
  const days = certificateDays(site);
  return site.certificateError !== null || (days !== null && days < 14);
}

/** I file di un reverse proxy non li serve nessuno. */
export const siteFilesUrl = (site: Site) =>
  site.kind === "proxy" || site.filesPath === null
    ? null
    : `/files?path=${encodeURIComponent(site.filesPath)}`;

export const sitePageUrl = (domain: string, tab?: string) =>
  `/webserver/${encodeURIComponent(domain)}${tab ? `?tab=${tab}` : ""}`;

/** Le impostazioni di un sito: /api/sites/update le vuole sempre tutte. */
export function siteSettings(site: Site): SiteSettings {
  return {
    domain: site.domain,
    aliases: site.aliases,
    kind: site.kind,
    phpVersion: site.phpVersion,
    proxyPort: site.proxyPort,
    nodeVersion: site.nodeVersion,
    startCommand: site.startCommand,
    engine: site.engine,
    publicDir: site.publicDir,
    rewrite: site.rewrite,
    ssl: site.ssl,
  };
}

export async function loadSites(): Promise<SiteList> {
  const empty = { supported: false, message: null, sites: [], phpVersions: [], nodeVersions: [], engines: [] };
  const response = await apiFetch("/api/sites");
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return { ...empty, error: body?.error ?? `impossibile leggere i siti (HTTP ${response.status})` };
  }
  return { ...((await response.json()) as Omit<SiteList, "error">), error: null };
}

export type PostResult = {
  error: string | null;
  /** la modifica è riuscita, ma ad esempio nginx è fermo */
  warning: string | null;
  jobId: string | null;
  /** solo da ssh/key-add e sftp, se la chiave l'ha creata Nyra */
  privateKey: string | null;
};

export async function post(path: string, payload: object): Promise<PostResult> {
  const failed = (error: string): PostResult => ({
    error,
    warning: null,
    jobId: null,
    privateKey: null,
  });
  try {
    const response = await apiFetch(path, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(payload),
    });
    const body = (await response.json().catch(() => null)) as Partial<PostResult> | null;
    if (!response.ok) return failed(body?.error ?? `operazione fallita (HTTP ${response.status})`);
    return {
      error: null,
      warning: body?.warning ?? null,
      jobId: body?.jobId ?? null,
      privateKey: body?.privateKey ?? null,
    };
  } catch {
    return failed("server non raggiungibile");
  }
}
