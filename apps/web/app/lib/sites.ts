import { apiFetch } from "~/lib/api";

// Tipi speculari a @nyra/protocol (sites.ts): duplicati qui per non
// trascinare zod nel bundle client, come nelle altre pagine.
export type SiteKind = "static" | "php" | "node" | "proxy";
/** "failed": l'app si è fermata e Nyra la sta riavviando. */
export type SiteAppState = "active" | "inactive" | "failed" | "unknown";
export type SiteEngine = "nginx" | "apache" | "openlitespeed" | "frankenphp";
export type SiteRewrite = "default" | "none" | "wordpress" | "prestashop" | "spa" | "html";
/** Con FrankenPHP: l'app resta in memoria tra una richiesta e l'altra. */
export type SiteWorker = "none" | "laravel" | "symfony";
export type SiteSslMode = "none" | "letsencrypt" | "manual" | "selfsigned";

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
  worker: SiteWorker;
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
  /** quelle di LSPHP, il PHP dei siti con OpenLiteSpeed */
  lsphpVersions: string[];
  /** quelle di FrankenPHP, che contiene il suo PHP */
  frankenphpVersions: string[];
  nodeVersions: string[];
  engines: SiteEngine[];
};

export type SiteList = SiteOptions & {
  supported: boolean;
  message: string | null;
  /** nginx non è ancora installato: i siti si preparano ma non rispondono */
  nginxPending: boolean;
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
    hint: "Usa il PHP di LiteSpeed (LSPHP). Dei file .htaccess legge solo le regole di riscrittura, e solo all'avvio: dopo una modifica riavvialo dall'App Store.",
  },
  {
    value: "frankenphp",
    label: "nginx + FrankenPHP",
    hint: "Per Laravel e Symfony, che può tenere in memoria. Ha un PHP suo e per ogni sito resta acceso un server. I file .htaccess vengono ignorati.",
  },
];

/** Tenere in memoria l'app, solo con FrankenPHP. */
export const WORKERS: Array<{ value: SiteWorker; label: string; hint: string }> = [
  {
    value: "none",
    label: "No, riparte a ogni richiesta",
    hint: "Va bene per qualsiasi sito PHP.",
  },
  {
    value: "laravel",
    label: "Laravel (Octane)",
    hint: "Serve il pacchetto laravel/octane: \"php artisan octane:install --server=frankenphp\" crea il file public/frankenphp-worker.php. Finché non c'è il sito funziona senza.",
  },
  {
    value: "symfony",
    label: "Symfony",
    hint: "Usa public/index.php: serve Symfony 7.4 o successivo, oppure il pacchetto runtime/frankenphp-symfony.",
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

/** FrankenPHP esegue solo PHP. */
export const engineAllowed = (engine: SiteEngine, kind: SiteKind) =>
  engine !== "frankenphp" || kind === "php";

/** I file li serve nginx, quindi valgono le sue regole di riscrittura. */
export const nginxServesFiles = (engine: SiteEngine) => engine === "nginx" || engine === "frankenphp";

/** Un'app sempre accesa, da riavviare quando cambiano i suoi file. */
export const restartable = (site: Pick<SiteSettings, "kind" | "engine">) =>
  site.kind === "node" || (site.kind === "php" && site.engine === "frankenphp");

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
    worker: site.worker,
    ssl: site.ssl,
  };
}

export async function loadSites(): Promise<SiteList> {
  const empty = { supported: false, message: null, nginxPending: false, sites: [], phpVersions: [], lsphpVersions: [], frankenphpVersions: [], nodeVersions: [], engines: [] };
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

const byVersion = (a: string, b: string) => b.localeCompare(a, undefined, { numeric: true });

/** Il PHP dei web server che ne hanno uno proprio: si scarica al salvataggio. */
type OwnPhp = { app: "lsphp" | "frankenphp"; name: string; installed: "lsphpVersions" | "frankenphpVersions" };

const OWN_PHP: Partial<Record<SiteEngine, OwnPhp>> = {
  openlitespeed: { app: "lsphp", name: "LSPHP", installed: "lsphpVersions" },
  frankenphp: { app: "frankenphp", name: "FrankenPHP", installed: "frankenphpVersions" },
};

export const ownPhp = (site: Pick<SiteSettings, "kind" | "engine">): OwnPhp | null =>
  (site.kind === "php" && OWN_PHP[site.engine]) || null;

/** Le versioni di PHP che un sito può scegliere. Se il web server ha un PHP suo
 * anche quelle installate per gli altri e quelle pubblicate, se si conoscono. */
export function phpChoices(
  engine: SiteEngine,
  options: SiteOptions,
  published: string[] = [],
): string[] {
  const own = OWN_PHP[engine];
  if (!own) return options.phpVersions;
  return [...new Set([...options[own.installed], ...options.phpVersions, ...published])].sort(byVersion);
}

async function read<T>(path: string): Promise<T> {
  const response = await apiFetch(path);
  const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
  if (!response.ok || !body) throw new Error(body?.error ?? `HTTP ${response.status}`);
  return body;
}

/** Le versioni che si possono scaricare, tranne quelle fuori supporto. */
export async function publishedPhp(app: OwnPhp["app"]): Promise<string[]> {
  const { versions } = await read<{ versions: { series: string; support: string | null }[] }>(
    `/api/stack/versions?app=${app}`,
  );
  return versions.filter((item) => item.support !== "eol").map((item) => item.series);
}

/** Installa il PHP del web server se manca alla versione scelta; restituisce
 * l'errore, o null. */
async function installPhp({ app, name, installed }: OwnPhp, series: string): Promise<string | null> {
  try {
    const options = await read<SiteOptions>("/api/sites");
    if (options[installed].includes(series)) return null;
    const { versions } = await read<{ versions: { version: string; series: string }[] }>(
      `/api/stack/versions?app=${app}`,
    );
    const latest = versions.find((item) => item.series === series);
    if (!latest) {
      return `Non c'è ${name} ${series} per questo sistema: scegli un'altra versione di PHP o un altro web server.`;
    }
    const started = await post("/api/stack/install", { app, version: latest.version });
    if (started.error || !started.jobId) return `${name} ${series}: ${started.error ?? "installazione non avviata"}`;
    for (;;) {
      await new Promise((resolve) => setTimeout(resolve, 1000));
      const job = await read<{ state: string; error: string | null }>(
        `/api/stack/job/${encodeURIComponent(started.jobId)}`,
      );
      if (job.state === "error") return `${name} ${series} non è stato installato: ${job.error ?? "errore sconosciuto"}`;
      if (job.state !== "running") return null;
    }
  } catch (error) {
    return `${name} ${series}: ${error instanceof Error ? error.message : "server non raggiungibile"}`;
  }
}

/** Crea o modifica un sito. Prima scarica il PHP del web server, se manca. */
export async function saveSite(action: "create" | "update", settings: SiteSettings): Promise<PostResult> {
  const own = ownPhp(settings);
  if (own && settings.phpVersion) {
    const error = await installPhp(own, settings.phpVersion);
    if (error) return { error, warning: null, jobId: null, privateKey: null };
  }
  return post(`/api/sites/${action}`, settings);
}
