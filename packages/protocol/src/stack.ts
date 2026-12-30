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
  /** Le versioni di Composer installate: arrivano con PHP e valgono per tutti i
   * siti. Due solo se c'è un PHP troppo vecchio per l'ultima. */
  composer: z.array(
    z.object({
      version: z.string(),
      update: z.string().nullable(),
      supportEndsAt: z.string().nullable(),
    }),
  ),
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

/** Valori delle impostazioni per chiave: numeri (le dimensioni in MB), "on", "off"
 * o una delle opzioni. Quali siano ammessi lo sa l'agent. */
export const StackSettingValues = z.record(z.string().regex(/^[a-zA-Z]{1,30}$/, "invalid setting"), z.string().max(4000));

export const StackSetting = z.object({
  key: z.string(),
  group: z.string(),
  label: z.string(),
  hint: z.string(),
  /** size è in MB. */
  kind: z.enum(["size", "number", "switch", "choice", "timezone", "functions"]),
  unit: z.string(),
  min: z.number().int(),
  max: z.number().int(),
  /** Cosa significa 0, vuoto se non è un valore speciale. */
  zero: z.string(),
  options: z.array(z.object({ value: z.string(), label: z.string() })),
  /** Il nome nel file. */
  directive: z.string(),
  /** Il valore del programma quando il file non lo indica. */
  default: z.string(),
  /** Quello che vale; null se nel file c'è qualcosa che il modulo non sa mostrare. */
  value: z.string().nullable(),
  /** Com'è scritto nel file, null se non c'è. */
  raw: z.string().nullable(),
  /** Un altro file che vince su questo, scritto dal database stesso. */
  overridden: z.string().nullable(),
});
export type StackSetting = z.infer<typeof StackSetting>;

export const StackSettingsResult = z.object({
  file: z.string(),
  /** Da rimandare per salvare. */
  version: z.string(),
  settings: z.array(StackSetting),
});
export type StackSettingsResult = z.infer<typeof StackSettingsResult>;

/** ok: ci sta anche il caso peggiore. tight: ci sta l'uso normale. over: con le
 * cache piene la RAM non basta. */
export const MemoryLevel = z.enum(["ok", "tight", "over"]);
export type MemoryLevel = z.infer<typeof MemoryLevel>;

export const MemoryItem = z.object({
  /** L'id dell'istanza, o il dominio di un sito. */
  id: z.string(),
  name: z.string(),
  app: StackAppId,
  series: StackSeries,
  /** Presente per ciò che appartiene a un sito. */
  domain: z.string().nullable(),
  /** false se è fermo: non conta nella stima. */
  running: z.boolean(),
  /** RAM occupata adesso, senza la cache dei file; null se non si sa. */
  nowBytes: z.number().int().nullable(),
  /** Lavorando normalmente, con le cache piene. */
  steadyBytes: z.number().int(),
  /** Con tutte le richieste e le connessioni ammesse insieme. */
  peakBytes: z.number().int(),
  parts: z.array(z.object({ label: z.string(), steadyBytes: z.number().int(), peakBytes: z.number().int() })),
  /** Perché il massimo non si può prevedere, null se si può. */
  unlimited: z.string().nullable(),
});
export type MemoryItem = z.infer<typeof MemoryItem>;

export const MemorySuggestion = z.object({
  id: z.string(),
  name: z.string(),
  app: StackAppId,
  series: StackSeries,
  /** Se c'è, è un limite di quel sito e non un'impostazione dell'app. */
  domain: z.string().nullable(),
  key: z.string(),
  label: z.string(),
  current: z.string(),
  value: z.string(),
  unit: z.string(),
  reason: z.string(),
});
export type MemorySuggestion = z.infer<typeof MemorySuggestion>;

export const StackMemoryResult = z.object({
  totalBytes: z.number().int(),
  availableBytes: z.number().int(),
  swapBytes: z.number().int(),
  /** Sistema, Docker, Nyra e ogni altro programma. */
  otherBytes: z.number().int(),
  /** Tenuta libera per il sistema. */
  reserveBytes: z.number().int(),
  nowBytes: z.number().int(),
  steadyBytes: z.number().int(),
  peakBytes: z.number().int(),
  level: MemoryLevel,
  items: z.array(MemoryItem),
  suggestions: z.array(MemorySuggestion),
});
export type StackMemoryResult = z.infer<typeof StackMemoryResult>;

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

/** In "memory" le sessioni stanno in RAM e un riavvio del server le cancella. */
export const PhpSessionStore = z.enum(["disk", "memory", "redis"]);
export type PhpSessionStore = z.infer<typeof PhpSessionStore>;

export const StackSessionsResult = z.object({
  store: PhpSessionStore,
  redis: z.string().nullable(),
  /** I siti che seguono questa scelta. */
  sites: z.array(z.string()),
  /** Quelli che ne hanno una loro, scritta a mano nella configurazione. */
  custom: z.array(z.string()),
  /** Le versioni di Redis installate. */
  choices: z.array(z.object({ series: z.string(), name: z.string(), active: z.boolean() })),
  /** Dimensione massima di tutte le sessioni in RAM. */
  memoryMb: z.number().int(),
});
export type StackSessionsResult = z.infer<typeof StackSessionsResult>;

export const StackAction = z.enum(["install", "upgrade", "remove", "backup", "restore", "drop", "config", "extensions"]);
export type StackAction = z.infer<typeof StackAction>;

export const StackServiceAction = z.enum(["start", "stop", "restart"]);
export type StackServiceAction = z.infer<typeof StackServiceAction>;

export const StackJob = z.object({
  id: PkgJobId,
  /** "files" per i backup dei file di un sito: series è il dominio. */
  app: z.enum([...StackAppId.options, "files", "composer"]),
  series: z.string(),
  action: StackAction,
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type StackJob = z.infer<typeof StackJob>;
