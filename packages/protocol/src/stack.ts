import { z } from "zod";
import { PkgJobId, PkgJobState, ServiceState } from "./catalog.js";

/** App che Nyra installa da sé sotto /nyra, estraendo i pacchetti ufficiali
 * firmati: più serie della stessa app possono convivere, tranne per i web server. */
export const StackAppId = z.enum(["nginx", "apache", "openlitespeed", "php", "lsphp", "frankenphp", "mariadb", "mysql", "postgresql", "mongodb", "redis", "node"]);
export type StackAppId = z.infer<typeof StackAppId>;

/** Serie di una versione ("11.4", "24" per Node.js): identifica l'istanza e la sua cartella. */
export const StackSeries = z.string().regex(/^\d{1,4}(\.\d{1,4})?$/, "invalid series");
export type StackSeries = z.infer<typeof StackSeries>;

/** Versione completa ("11.4.14"). Quella di FrankenPHP contiene prima la versione
 * di PHP ("8.5.14-1.14.3"). La forma è solo la prima barriera: l'agent
 * accetta soltanto versioni presenti nell'indice ufficiale che ha letto lui. */
export const StackVersionId = z.string().regex(/^\d{1,4}(\.\d{1,4}){1,3}(-\d{1,4}(\.\d{1,4}){2})?$/, "invalid version");
export type StackVersionId = z.infer<typeof StackVersionId>;

/** stable: serie corrente senza una scadenza lunga dichiarata come le LTS. */
export const StackSupport = z.enum(["lts", "stable", "rolling", "eol"]);
export type StackSupport = z.infer<typeof StackSupport>;

export const StackVersion = z.object({
  version: StackVersionId,
  series: StackSeries,
  support: StackSupport,
  /** Fine supporto della serie (YYYY-MM-DD), null se ignota. */
  supportEndsAt: z.string().nullable(),
  releasedAt: z.string().nullable(),
  prerelease: z.boolean(),
});
export type StackVersion = z.infer<typeof StackVersion>;

export const StackVersionsResult = z.object({
  /** Dalla più recente. Solo versioni pubblicate per questo sistema. */
  versions: z.array(StackVersion),
});
export type StackVersionsResult = z.infer<typeof StackVersionsResult>;

export const StackApp = z.object({
  id: StackAppId,
  name: z.string(),
  description: z.string(),
  category: z.enum(["webserver", "php", "runtime", "database"]),
  /** true quando si può installare una sola versione alla volta. */
  single: z.boolean(),
});
export type StackApp = z.infer<typeof StackApp>;

export const StackInstance = z.object({
  /** "mariadb@11.4"; solo "nginx" per le app con una versione alla volta */
  id: z.string(),
  app: StackAppId,
  name: z.string(),
  series: StackSeries,
  version: StackVersionId,
  /** 0 se l'app non usa una porta (PHP risponde su un socket). */
  port: z.number().int(),
  /** false quando l'app è stata rimossa conservando i dati. */
  installed: z.boolean(),
  /** null quando l'app non è installata o non è un servizio (Node.js, LSPHP, FrankenPHP). */
  serviceState: ServiceState.nullable(),
  /** Cosa non va nel servizio, già spiegato; null se va tutto bene. */
  problem: z.string().nullable(),
  /** Da quando il servizio è attivo e quanta memoria usa, null se non si sa. */
  startedAt: z.string().nullable(),
  memoryBytes: z.number().int().nullable(),
  /** Versione a cui si può aggiornare, null se non risulta. */
  update: StackVersionId.nullable(),
  /** Supporto della serie e sua fine (YYYY-MM-DD), null se ignoti. */
  support: StackSupport.nullable(),
  supportEndsAt: z.string().nullable(),
  /** Estensioni di PHP aggiunte dal pannello, vuoto per le altre app. */
  extensions: z.array(z.string()),
});
export type StackInstance = z.infer<typeof StackInstance>;

export const StackListResult = z.object({
  supported: z.boolean(),
  message: z.string().nullable(),
  apps: z.array(StackApp),
  instances: z.array(StackInstance),
  /** Ultima ricerca di aggiornamenti riuscita per tutte le app installate. */
  checkedAt: z.string().nullable(),
  checking: z.boolean(),
  /** Nomi delle app di cui l'ultima lettura delle versioni è fallita. */
  checkFailed: z.array(z.string()),
});
export type StackListResult = z.infer<typeof StackListResult>;

/** Ciò che serve solo guardando un singolo servizio. */
export const StackStatusResult = z.object({
  /** "nyra-nginx.service" */
  service: z.string(),
  /** Riparte da solo quando si riavvia il server. */
  autostart: z.boolean(),
  /** Riavvii automatici dopo un'interruzione, null se non si sa. */
  restarts: z.number().int().nullable(),
  tasks: z.number().int().nullable(),
  /** Le cartelle dell'app. */
  program: z.string(),
  config: z.string(),
  data: z.string(),
  logs: z.string(),
  /** Domini dei siti che dipendono dal servizio. */
  sites: z.array(z.string()),
});
export type StackStatusResult = z.infer<typeof StackStatusResult>;

/** error: il log degli errori dell'app. service: avvii e arresti, dal journal. */
export const StackLogSource = z.enum(["error", "service"]);
export type StackLogSource = z.infer<typeof StackLogSource>;

/** Testo di un file di configurazione. */
export const ConfigContent = z.string().max(1_000_000);

export const StackConfigFile = z.object({
  /** "php.ini" */
  name: z.string(),
  path: z.string(),
  content: z.string(),
  /** Da rimandare per salvare: se il file nel frattempo cambia, si viene avvisati. */
  version: z.string(),
  /** Com'era prima dell'ultima modifica dal pannello. */
  previous: z.string().nullable(),
});
export type StackConfigFile = z.infer<typeof StackConfigFile>;

export const StackConfigResult = z.object({
  files: z.array(StackConfigFile),
});
export type StackConfigResult = z.infer<typeof StackConfigResult>;

/** Nome di un'estensione di PHP, com'è in quello del pacchetto ("pdo-odbc"). */
export const PhpExtensionName = z.string().regex(/^[a-z0-9][a-z0-9-]{0,39}$/, "invalid extension");

export const PhpExtension = z.object({
  name: PhpExtensionName,
  /** Vuota se Nyra non la descrive. */
  description: z.string(),
  enabled: z.boolean(),
  /** Perché non si può aggiungere, null se si può. */
  unavailable: z.string().nullable(),
});
export type PhpExtension = z.infer<typeof PhpExtension>;

export const StackExtensionsResult = z.object({
  /** I moduli che PHP carica adesso, compresi quelli inclusi. */
  modules: z.array(z.string()),
  /** Quelle aggiunte e quelle che si possono aggiungere. */
  extensions: z.array(PhpExtension),
  /** Versione a cui passa anche PHP cambiando le estensioni, null se resta la stessa. */
  update: StackVersionId.nullable(),
});
export type StackExtensionsResult = z.infer<typeof StackExtensionsResult>;

export const StackAction = z.enum(["install", "upgrade", "remove", "backup", "restore", "drop", "config", "extensions"]);
export type StackAction = z.infer<typeof StackAction>;

export const StackServiceAction = z.enum(["start", "stop", "restart"]);
export type StackServiceAction = z.infer<typeof StackServiceAction>;

export const StackJob = z.object({
  id: PkgJobId,
  /** "files" per i backup dei file di un sito: series è il dominio. */
  app: z.enum([...StackAppId.options, "files"]),
  series: z.string(),
  action: StackAction,
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type StackJob = z.infer<typeof StackJob>;
