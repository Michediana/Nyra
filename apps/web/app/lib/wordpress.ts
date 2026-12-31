import { readJson } from "~/lib/read";

export type WordPressExtension = {
  slug: string;
  name: string;
  version: string;
  active: boolean;
  /** Il tema attivo dipende da lui. */
  parent: boolean;
  update: string | null;
};
export type WordPressDebug = {
  enabled: boolean;
  log: boolean;
  display: boolean;
  scripts: boolean;
  queries: boolean;
};
export type WordPressAuto = {
  managed: boolean;
  core: "none" | "minor" | "all";
  plugins: boolean;
  themes: boolean;
};

/** SiteWordPressInfo in @nyra/protocol, solo ciò che si mostra. */
export type WordPressInfo = {
  version: string;
  title: string;
  home: string;
  locale: string;
  multisite: boolean;
  core: { minor: string | null; major: string | null };
  plugins: WordPressExtension[];
  themes: WordPressExtension[];
  admins: Array<{ id: number; login: string; email: string }>;
  maintenance: boolean;
  indexing: boolean;
  debug: WordPressDebug;
  cronDisabled: boolean;
  updaterDisabled: boolean;
  automaticPlugins: number;
  database: { name: string; host: string; prefix: string };
};
export type WordPressMeasure = {
  id: string;
  active: boolean;
  basic: boolean;
  revert: boolean;
  problem: string;
};
export type WordPressPoint = { id: string; createdAt: string; reason: string; version: string };

/** SiteWordPressResult in @nyra/protocol. */
export type WordPressData = {
  problem: string | null;
  path: string | null;
  version: string;
  jobId: string | null;
  error: string | null;
  info: WordPressInfo | null;
  measures: WordPressMeasure[];
  points: WordPressPoint[];
  protectUser: string | null;
  cron: boolean;
  auto: WordPressAuto;
  autoError: string | null;
  checkedAt: string | null;
  unlinked: boolean;
};

/** SiteWordPressListResult in @nyra/protocol. */
export type WordPressSummary = {
  domain: string;
  title: string;
  version: string;
  core: boolean;
  plugins: number;
  themes: number;
  checkedAt: string | null;
  error: string | null;
  autoError: string | null;
  jobId: string | null;
  managed: boolean;
  enabled: boolean;
};

export const readWordPress = (domain: string) =>
  readJson<WordPressData>(`/api/sites/wordpress?domain=${encodeURIComponent(domain)}`);

/** Tutto ciò che c'è da aggiornare. core null se è già l'ultimo. */
export function wordPressUpdates(info: WordPressInfo) {
  const slugs = (list: WordPressExtension[]) =>
    list.filter((item) => item.update !== null).map((item) => item.slug);
  return {
    core: info.core.major ? ("all" as const) : info.core.minor ? ("minor" as const) : null,
    plugins: slugs(info.plugins),
    themes: slugs(info.themes),
  };
}

/** Le misure di sicurezza del WP Toolkit di Plesk. */
export const MEASURES: Record<string, { label: string; hint: string }> = {
  "wp-config": {
    label: "Blocca wp-config.php dal web",
    hint: "Contiene la password del database: non deve uscire nemmeno se PHP si ferma.",
  },
  "uploads-php": {
    label: "Niente PHP nella cartella uploads",
    hint: "È dove finisce di solito il codice caricato da chi attacca un sito.",
  },
  "cache-php": {
    label: "Niente PHP nelle cartelle di cache",
    hint: "Toglila se un plugin di cache smette di funzionare.",
  },
  "includes-php": {
    label: "Niente PHP in wp-includes",
    hint: "Sono file interni, che nessuno deve aprire direttamente.",
  },
  sensitive: {
    label: "Blocca i file riservati",
    hint: "Log, copie, script, esportazioni del database e la pagina che rivela la versione.",
  },
  permissions: {
    label: "Correggi i permessi dei file",
    hint: "Solo il sito può modificare i suoi file e leggere wp-config.php.",
  },
  keys: {
    label: "Rinnova le chiavi di sicurezza",
    hint: "Tutti gli utenti dovranno entrare di nuovo.",
  },
  "file-edit": {
    label: "Disattiva l'editor dei file nella bacheca",
    hint: "Chi ruba un accesso non può cambiare il codice da lì.",
  },
  "admin-name": {
    label: "Cambia il nome dell'utente admin",
    hint: "È il primo che viene provato. Il nome nuovo si legge nel log dell'operazione.",
  },
  xmlrpc: {
    label: "Blocca xmlrpc.php",
    hint: "Lo usano l'app di WordPress per telefoni e Jetpack: con loro lascialo aperto.",
  },
  authors: {
    label: "Blocca la ricerca degli autori",
    hint: "Impedisce di scoprire i nomi degli utenti con ?author=1.",
  },
  hotlink: {
    label: "Blocca le immagini usate da altri siti",
    hint: "Anche le anteprime sui social e la ricerca immagini potrebbero non vederle.",
  },
  concat: {
    label: "Non unire gli script della bacheca",
    hint: "Evita richieste pesanti a load-scripts.php. La bacheca carica più file.",
  },
  pingbacks: {
    label: "Spegni i pingback",
    hint: "Li usano gli attacchi per far lavorare il tuo sito contro altri.",
  },
  "db-prefix": {
    label: "Cambia il prefisso delle tabelle",
    hint: "Al posto di wp_. Qualche plugin che lo ha scritto nel codice può smettere di funzionare.",
  },
};
