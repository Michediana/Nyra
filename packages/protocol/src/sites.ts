import { z } from "zod";
import { PkgJobId, PkgJobState } from "./catalog.js";
import { DbExistingName, DbManagedInstanceId } from "./db.js";
import { StackSetting, StackSettingValues } from "./stack.js";

/** Dominio di un sito (anche il nome della directory di configurazione e il
 * suffisso del file vhost): solo minuscole, cifre, "-" e ".", etichette non
 * vuote. Niente slash o metacaratteri: il dominio finisce in path e file. */
export const SiteDomain = z
  .string()
  .min(1)
  .max(253)
  .regex(
    /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/,
    "invalid domain",
  );
export type SiteDomain = z.infer<typeof SiteDomain>;

export const MAX_SITE_ALIASES = 10;

/** Come viene servito il sito: file statici, PHP via FPM (fastcgi), app Node.js
 * tenuta accesa da Nyra oppure reverse proxy verso un'app locale. */
export const SiteKind = z.enum(["static", "php", "node", "proxy"]);
export type SiteKind = z.infer<typeof SiteKind>;

/** Serie di PHP ("8.4"). La forma è solo la prima barriera: l'agent accetta
 * soltanto quelle installate. */
export const SitePhpVersion = z.string().regex(/^\d{1,2}\.\d{1,2}$/, "invalid PHP version");
export type SitePhpVersion = z.infer<typeof SitePhpVersion>;

/** Serie di Node.js ("24"): anche qui l'agent accetta solo quelle installate. */
export const SiteNodeVersion = z.string().regex(/^\d{1,4}$/, "invalid Node.js version");
export type SiteNodeVersion = z.infer<typeof SiteNodeVersion>;

/** Comando che avvia un'app Node.js. Lo esegue una shell con l'utente del sito,
 * nella sua cartella; finisce anche nel servizio systemd, quindi una riga sola. */
export const SiteStartCommand = z
  .string()
  .max(1000)
  .regex(/^[^\x00-\x20\x7f][^\x00-\x1f\x7f]*$/, "invalid start command");
export type SiteStartCommand = z.infer<typeof SiteStartCommand>;

/** Chi serve i file e il PHP di un sito. nginx riceve sempre le richieste:
 * con apache e openlitespeed le passa a quel server, che legge i .htaccess; con
 * frankenphp gli passa solo quelle PHP e serve da sé i file.
 * Non vale per i siti proxy e Node.js. */
export const SiteEngine = z.enum(["nginx", "apache", "openlitespeed", "frankenphp"]);
export type SiteEngine = z.infer<typeof SiteEngine>;

/** Sottocartella del sito esposta sul web ("public"); vuota se è il sito intero.
 * Niente "..", cartelle nascoste o caratteri speciali: finisce nella
 * configurazione dei web server. Non con OpenLiteSpeed: vedi checkRequirements. */
export const SitePublicDir = z
  .string()
  .max(255)
  .regex(
    /^([A-Za-z0-9_-][A-Za-z0-9_.-]*(\/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*)?$/,
    "invalid public directory",
  );
export type SitePublicDir = z.infer<typeof SitePublicDir>;

/** Cosa fa nginx con gli indirizzi che non sono un file. Apache e OpenLiteSpeed
 * usano invece i .htaccess del sito.
 * - default: PHP passa tutto a index.php, statico risponde 404
 * - wordpress, prestashop, none (404): solo PHP
 * - spa (index.html), html (/pagina → pagina.html): solo statico
 * Una regola che non vale per il tipo di sito diventa default. */
export const SiteRewrite = z.enum(["default", "none", "wordpress", "prestashop", "spa", "html"]);
export type SiteRewrite = z.infer<typeof SiteRewrite>;

/** Con FrankenPHP l'app può restare in memoria tra una richiesta e l'altra.
 * - laravel: serve Octane, che crea public/frankenphp-worker.php
 * - symfony: usa public/index.php, dalla 7.4 o con runtime/frankenphp-symfony
 * Finché il file non c'è il sito funziona senza. Con gli altri motori diventa none. */
export const SiteWorker = z.enum(["none", "laravel", "symfony"]);
export type SiteWorker = z.infer<typeof SiteWorker>;

export const SiteLetsencryptEmail = z
  .string()
  .max(255)
  .regex(/^[^\s@]+@[^\s@]+\.[^\s@]+$/, "invalid email");

export const SiteSslMode = z.enum(["none", "letsencrypt", "manual", "selfsigned"]);
export type SiteSslMode = z.infer<typeof SiteSslMode>;

/** Configurazione TLS del sito. Con "letsencrypt" i percorsi vengono impostati
 * dall'agent dopo l'emissione (site.ssl.issue); con "manual" li indica
 * l'utente; con "selfsigned" il certificato lo crea e lo rinnova l'agent, che
 * lo firma con la CA del server (site.ca). Il vhost 443 viene generato solo quando i file esistono davvero. */
export const SiteSsl = z.object({
  mode: SiteSslMode.default("none"),
  certPath: z.string().max(1024).nullable().default(null),
  keyPath: z.string().max(1024).nullable().default(null),
  /** Redirige tutto il traffico HTTP su HTTPS quando il certificato è attivo. */
  redirectHttp: z.boolean().default(true),
  letsencryptEmail: SiteLetsencryptEmail.nullable().default(null),
});
export type SiteSsl = z.infer<typeof SiteSsl>;

const SSL_NONE: SiteSsl = {
  mode: "none",
  certPath: null,
  keyPath: null,
  redirectHttp: true,
  letsencryptEmail: null,
};

/** Impostazioni modificabili di un sito (payload di site.create/site.update). */
export const SiteSettings = z
  .object({
    domain: SiteDomain,
    aliases: z.array(SiteDomain).max(MAX_SITE_ALIASES).default([]),
    kind: SiteKind,
    phpVersion: SitePhpVersion.nullable().default(null),
    /** Per i siti Node.js viene ignorata: la assegna l'agent. */
    proxyPort: z.number().int().min(1).max(65535).nullable().default(null),
    nodeVersion: SiteNodeVersion.nullable().default(null),
    startCommand: SiteStartCommand.nullable().default(null),
    engine: SiteEngine.default("nginx"),
    publicDir: SitePublicDir.default(""),
    rewrite: SiteRewrite.default("default"),
    worker: SiteWorker.default("none"),
    ssl: SiteSsl.default(() => ({ ...SSL_NONE })),
  })
  .refine((site) => site.kind !== "php" || site.phpVersion !== null, {
    message: "phpVersion è obbligatorio per i siti PHP",
  })
  .refine((site) => site.kind !== "proxy" || site.proxyPort !== null, {
    message: "proxyPort è obbligatorio per i siti proxy",
  })
  .refine(
    (site) =>
      site.kind !== "node" || (site.nodeVersion !== null && site.startCommand !== null),
    { message: "nodeVersion e startCommand sono obbligatori per i siti Node.js" },
  )
  .refine(
    (site) =>
      site.ssl.mode !== "manual" ||
      (site.ssl.certPath !== null && site.ssl.keyPath !== null),
    { message: "certPath e keyPath sono obbligatori con SSL manuale" },
  );
export type SiteSettings = z.infer<typeof SiteSettings>;

/** "failed": l'app si è fermata e Nyra la sta riavviando. */
export const SiteAppState = z.enum(["active", "inactive", "failed", "unknown"]);
export type SiteAppState = z.infer<typeof SiteAppState>;

/** Un database usato dal sito. È solo un'indicazione per il pannello: gli utenti
 * si leggono dall'istanza e la password non viene mai conservata. */
export const SiteDatabase = z.object({
  instanceId: DbManagedInstanceId,
  name: DbExistingName,
});
export type SiteDatabase = z.infer<typeof SiteDatabase>;

export const Site = z.object({
  domain: SiteDomain,
  aliases: z.array(SiteDomain),
  kind: SiteKind,
  phpVersion: SitePhpVersion.nullable(),
  proxyPort: z.number().int().nullable(),
  nodeVersion: SiteNodeVersion.nullable(),
  startCommand: SiteStartCommand.nullable(),
  engine: SiteEngine,
  publicDir: SitePublicDir,
  rewrite: SiteRewrite,
  worker: SiteWorker,
  ssl: SiteSsl,
  /** true quando i file del certificato esistono sul disco: solo allora il
   * vhost espone anche la porta 443. */
  certificateReady: z.boolean(),
  /** Scadenza del certificato in uso; null se non c'è o non si può leggere. */
  certificateExpiresAt: z.string().nullable(),
  /** Perché l'ultimo rinnovo automatico non è riuscito. */
  certificateError: z.string().nullable(),
  /** Cartella del sito sul filesystem reale; sul web c'è root/publicDir. */
  root: z.string(),
  /** La cartella del sito come la vede il file manager; null se ne è fuori. */
  filesPath: z.string().nullable(),
  /** Collegati con site.database.link; possono non esistere più. */
  databases: z.array(SiteDatabase),
  /** true quando il vhost è linkato nella directory dei siti attivi di nginx. */
  enabled: z.boolean(),
  /** Stato dell'app, solo per i siti Node.js abilitati. */
  appState: SiteAppState.nullable(),
  createdAt: z.string(),
});
export type Site = z.infer<typeof Site>;

export const SiteListResult = z.object({
  /** false quando la directory dei vhost nginx non è stata trovata
   * (tipicamente nginx non è installato): le mutazioni verranno rifiutate. */
  supported: z.boolean(),
  message: z.string().nullable(),
  /** true finché l'nginx di Nyra non è installato: i siti si possono preparare
   * lo stesso e rispondono da quando lo si installa. */
  nginxPending: z.boolean(),
  sites: z.array(Site),
  /** Versioni di PHP che un sito può usare, dalla più recente. */
  phpVersions: z.array(SitePhpVersion),
  /** Quelle dei siti con OpenLiteSpeed, che usa il PHP di LiteSpeed (LSPHP). */
  lsphpVersions: z.array(SitePhpVersion),
  /** Quelle dei siti con FrankenPHP, che contiene il suo PHP. */
  frankenphpVersions: z.array(SitePhpVersion),
  /** Serie di Node.js che un sito può usare, dalla più recente. */
  nodeVersions: z.array(SiteNodeVersion),
  /** Server installati che si possono mettere dietro nginx. */
  engines: z.array(SiteEngine),
});
export type SiteListResult = z.infer<typeof SiteListResult>;

/** access ed error sono di nginx; engine è il log di Apache, OpenLiteSpeed o FrankenPHP. */
export const SiteLogSource = z.enum(["access", "error", "engine"]);
export type SiteLogSource = z.infer<typeof SiteLogSource>;

export const SiteSshKeyName = z.string().regex(/^[^\x00-\x20\x7f][^\x00-\x1f\x7f]{0,63}$/, "invalid key name");
/** Una riga di authorized_keys: l'agent ne tiene solo tipo e chiave. */
export const SiteSshPublicKey = z.string().max(8192).regex(/^[^\x00-\x1f\x7f]+$/, "invalid public key");
export const SiteSshFingerprint = z.string().regex(/^SHA256:[A-Za-z0-9+/]{43}$/, "invalid fingerprint");

export const SiteSshKey = z.object({
  name: SiteSshKeyName,
  type: z.string(),
  fingerprint: SiteSshFingerprint,
  createdAt: z.string(),
});
export type SiteSshKey = z.infer<typeof SiteSshKey>;

/** L'accesso SSH è attivo quando c'è almeno una chiave. */
export const SiteSshResult = z.object({
  /** false: message dice cosa manca. */
  supported: z.boolean(),
  message: z.string().nullable(),
  username: z.string().nullable(),
  port: z.number().int().nullable(),
  /** L'accesso c'è, ma qualcosa può impedire di entrare. */
  warning: z.string().nullable(),
  keys: z.array(SiteSshKey),
});
export type SiteSshResult = z.infer<typeof SiteSshResult>;

export const SiteSshKeyAddResult = z.object({
  fingerprint: SiteSshFingerprint,
  /** Solo se la chiave l'ha creata Nyra, che non la conserva. */
  privateKey: z.string().nullable(),
});
export type SiteSshKeyAddResult = z.infer<typeof SiteSshKeyAddResult>;

/** Nome di un utente di sistema: l'agent rifiuta quelli già usati o riservati. */
export const SiteSftpUsername = z.string().regex(/^[a-z][a-z0-9_-]{2,31}$/, "invalid sftp username");
/** Arriva da internet: più lunga di quella dei database. */
export const SiteSftpPassword = z.string().regex(/^[^\x00-\x1f\x7f]{12,128}$/, "invalid password");

export const SiteSftpAccount = z.object({
  username: SiteSftpUsername,
  /** Sottocartella del sito, vuota se vede il sito intero. */
  folder: SitePublicDir,
  /** Della chiave; null se si entra con la password. */
  fingerprint: SiteSshFingerprint.nullable(),
  /** Entra anche in FTPS, solo con la password. */
  ftps: z.boolean(),
  /** false: sospeso. */
  enabled: z.boolean(),
  createdAt: z.string(),
  warning: z.string().nullable(),
});
export type SiteSftpAccount = z.infer<typeof SiteSftpAccount>;

/** Il server FTPS, uno solo per tutti i siti. */
export const SiteFtps = z.object({
  installed: z.boolean(),
  installable: z.boolean(),
  /** Acceso: almeno un account lo usa. */
  active: z.boolean(),
  port: z.number().int(),
  /** Le porte per i dati, "30000-30099". */
  passive: z.string(),
  /** Il sito che dà il certificato; null se l'ha creato Nyra. */
  certificate: z.string().nullable(),
  /** SHA-256 del certificato, come la mostrano i client. */
  fingerprint: z.string().nullable(),
  warning: z.string().nullable(),
});
export type SiteFtps = z.infer<typeof SiteFtps>;

export const SiteSftpResult = z.object({
  /** false: message dice cosa manca. */
  supported: z.boolean(),
  message: z.string().nullable(),
  port: z.number().int().nullable(),
  accounts: z.array(SiteSftpAccount),
  /** null se gli account non si possono usare. */
  ftps: SiteFtps.nullable(),
});
export type SiteSftpResult = z.infer<typeof SiteSftpResult>;

/** Esito di una mutazione: warning non nullo quando la configurazione è stata
 * scritta ma nginx non ha potuto ricaricarla (es. servizio fermo). */
export const SiteMutateResult = z.object({
  warning: z.string().nullable(),
});
export type SiteMutateResult = z.infer<typeof SiteMutateResult>;

/** L'emissione di un certificato (certbot) può impiegare tempo: gira come job
 * asincrono nell'agent con polling, come i job pkg e docker. */
export const SiteJobKind = z.enum(["ssl.issue", "git.install", "ftps.install", "app.prepare"]);
export type SiteJobKind = z.infer<typeof SiteJobKind>;

export const SiteJob = z.object({
  id: PkgJobId,
  kind: SiteJobKind,
  /** Vuoto se il job non riguarda un sito solo. */
  domain: z.string(),
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type SiteJob = z.infer<typeof SiteJob>;

export const SiteJobStartResult = z.object({
  jobId: PkgJobId,
});
export type SiteJobStartResult = z.infer<typeof SiteJobStartResult>;

/** Le direttive di un sito che si possono aggiungere a quelle generate: nel
 * blocco server di nginx e nel pool di PHP-FPM. */
export const SiteConfigName = z.enum(["nginx", "php"]);
export type SiteConfigName = z.infer<typeof SiteConfigName>;

const phpLimit = (min: number, max: number) => z.number().int().min(min).max(max).nullable().default(null);

/** Limiti di PHP di un sito; null lascia il valore del php.ini. Da
 * executionSeconds dipende anche quanto i web server aspettano PHP. */
export const SitePhpSettings = z.object({
  /** memory_limit */
  memoryMb: phpLimit(32, 65536),
  /** max_execution_time e max_input_time; OpenLiteSpeed non aspetta più di un'ora. */
  executionSeconds: phpLimit(1, 3600),
  /** upload_max_filesize; post_max_size è poco più grande. OpenLiteSpeed si ferma a 2 GB. */
  uploadMb: phpLimit(1, 2000),
  /** max_input_vars */
  inputVars: phpLimit(100, 1_000_000),
  /** pm.max_children: richieste che PHP elabora insieme. */
  processes: phpLimit(1, 500),
  displayErrors: z.boolean().nullable().default(null),
  /** Le altre, per chiave del catalogo in SitePhpResult; quelle assenti hanno il
   * valore del php.ini. */
  other: StackSettingValues.default({}),
});
export type SitePhpSettings = z.infer<typeof SitePhpSettings>;

/** Una variabile d'ambiente di un'app Node.js. Il valore può avere più righe. */
export const SiteAppVariable = z.object({
  name: z.string().regex(/^[A-Za-z_][A-Za-z0-9_]{0,199}$/, "invalid variable name"),
  value: z.string().max(32768),
});
export type SiteAppVariable = z.infer<typeof SiteAppVariable>;

export const SiteAppSettings = z.object({
  /** Riavvia fermando l'app, invece di affiancarle una copia nuova. */
  simpleRestart: z.boolean(),
  /** Oltre questo limite l'app viene chiusa e riparte; null se non c'è. */
  memoryMb: z.number().int().min(64).max(1_048_576).nullable(),
  env: z.array(SiteAppVariable).max(200),
});
export type SiteAppSettings = z.infer<typeof SiteAppSettings>;

export const SiteAppReadResult = SiteAppSettings.extend({
  /** Variabili che decide Nyra: non si possono indicare. */
  reserved: z.array(z.string()),
});
export type SiteAppReadResult = z.infer<typeof SiteAppReadResult>;

/** Ciò che si capisce dal package.json. */
export const SiteAppProject = z.object({
  framework: z.string().nullable(),
  manager: z.enum(["npm", "pnpm", "yarn"]),
  /** Comando di avvio consigliato; null se non si capisce. */
  start: z.string().nullable(),
  install: z.string(),
  /** null se il progetto non va compilato. */
  build: z.string().nullable(),
  /** C'è già node_modules. */
  installed: z.boolean(),
  /** La versione di Node.js che chiede (engines.node). */
  engine: z.string().nullable(),
});
export type SiteAppProject = z.infer<typeof SiteAppProject>;

export const SiteAppStatusResult = z.object({
  state: SiteAppState,
  /** Fermata dal pannello: resta ferma anche se il server si riavvia. */
  stopped: z.boolean(),
  memoryBytes: z.number().int().nullable(),
  memoryMb: z.number().int().nullable(),
  startedAt: z.string().nullable(),
  /** Quante volte è ripartita da sola da quando è accesa. */
  restarts: z.number().int(),
  /** Perché si è fermata, se è in errore. */
  failure: z.string().nullable(),
  restarting: z.boolean(),
  /** Esito dell'ultimo riavvio; con error il sito è rimasto sulla copia di prima. */
  lastRestart: z
    .object({ at: z.string(), error: z.string().nullable(), warning: z.string().nullable() })
    .nullable(),
  project: SiteAppProject.nullable(),
});
export type SiteAppStatusResult = z.infer<typeof SiteAppStatusResult>;

export const SitePhpResult = z.object({
  /** false se il sito non ha un pool suo: non è PHP, o usa l'nginx di sistema. */
  supported: z.boolean(),
  settings: SitePhpSettings,
  /** I valori del php.ini; null se è senza limite. */
  defaults: SitePhpSettings,
  /** Campi che le direttive scritte a mano sostituiscono. */
  overridden: z.array(z.string()),
  /** Cosa può stare in settings.other, con il valore che vale per tutti. */
  catalog: z.array(StackSetting),
});
export type SitePhpResult = z.infer<typeof SitePhpResult>;

/** Gruppi di regole del WAF. xmlrpc blocca del tutto xmlrpc.php di WordPress. */
export const SiteWafRule = z.enum(["files", "sqli", "xss", "traversal", "code", "scanner", "xmlrpc"]);
export type SiteWafRule = z.infer<typeof SiteWafRule>;

/** Un indirizzo IP o una rete: l'agent controlla che siano validi. */
const WafNetwork = z.string().regex(/^[0-9a-fA-F:.]{2,45}(\/[0-9]{1,3})?$/, "invalid address");

export const SiteWafSettings = z.object({
  /** observe: registra ciò che bloccherebbe, senza bloccarlo. */
  mode: z.enum(["off", "observe", "block"]),
  rules: z.array(SiteWafRule).max(20),
  /** Per indirizzo IP, senza contare immagini, fogli di stile e simili. */
  requestsPerSecond: z.number().int().min(1).max(1000).nullable(),
  /** Invii alle pagine di accesso, per indirizzo IP. */
  loginsPerMinute: z.number().int().min(1).max(600).nullable(),
  /** Indirizzi a cui non si applica niente. */
  allow: z.array(WafNetwork).max(500),
  /** Indirizzi bloccati sempre, anche con observe. */
  block: z.array(WafNetwork).max(500),
  /** Percorsi a cui una regola non si applica; null per tutte. Con * in fondo
   * vale anche per ciò che inizia così. "rate" sono i limiti di richieste. */
  exceptions: z
    .array(
      z.object({
        path: z.string().regex(/^\/[^\x00-\x20\x7f"'\\;{}$|*]{0,253}\*?$/, "invalid path"),
        rule: z.enum([...SiteWafRule.options, "rate"]).nullable(),
      }),
    )
    .max(200),
  /** Il sito è dietro Cloudflare: l'indirizzo del visitatore è quello che dice lui. */
  cloudflare: z.boolean(),
});
export type SiteWafSettings = z.infer<typeof SiteWafSettings>;

export const SiteWafEvent = z.object({
  time: z.string(),
  ip: z.string(),
  /** Un gruppo di regole, "ip" per un indirizzo bloccato, "rate" per i limiti. */
  rule: z.string(),
  method: z.string(),
  uri: z.string(),
  /** Il percorso decodificato, quello delle eccezioni. */
  path: z.string(),
  agent: z.string(),
  blocked: z.boolean(),
});
export type SiteWafEvent = z.infer<typeof SiteWafEvent>;

export const SiteWafResult = z.object({
  settings: SiteWafSettings.extend({
    exceptions: z.array(z.object({ path: z.string(), rule: z.string() })),
  }),
  /** Gli ultimi, dal più recente. */
  events: z.array(SiteWafEvent),
});
export type SiteWafResult = z.infer<typeof SiteWafResult>;

/** Con * in fondo vale anche per ciò che inizia così. */
const CachePath = z.string().regex(/^\/[^\x00-\x20\x7f"'\\;{}$|*?#%]{0,253}\*?$/, "invalid path");

/** Pagine da salvare anche se l'applicazione non lo chiede. Valgono solo per le
 * richieste GET senza cookie, a parte quelli innocui. */
export const SiteCacheRules = z.object({
  enabled: z.boolean(),
  /** Vale il primo che corrisponde. query: anche con parametri nell'indirizzo. */
  paths: z
    .array(
      z.object({ path: CachePath, seconds: z.number().int().min(1).max(2_592_000), query: z.boolean() }),
    )
    .max(50),
  /** Vincono sempre su paths. */
  exclude: z.array(CachePath).max(100),
  /** Cookie che il sito non usa per decidere cosa mostrare. */
  cookies: z.array(z.string().regex(/^[A-Za-z0-9_.-]{1,64}\*?$/, "invalid cookie name")).max(50),
});
export type SiteCacheRules = z.infer<typeof SiteCacheRules>;

/** La cache delle pagine. OpenLiteSpeed salva ciò che chiede l'applicazione o che
 * ammettono le regole; nginx, per tutti gli altri siti, solo ciò che ammettono le
 * regole e se l'applicazione non lo vieta. */
export const SiteCacheResult = z.object({
  /** Chi la tiene. */
  server: z.enum(["openlitespeed", "nginx"]),
  enabled: z.boolean(),
  /** Perché il sito non può usarla, anche se è accesa; null se può. */
  problem: z.string().nullable(),
  bytes: z.number(),
  /** Il modulo di PrestaShop con OpenLiteSpeed mescola i dati dei clienti. */
  prestashop: z.boolean(),
  wordpress: z.boolean(),
  rules: SiteCacheRules,
  /** Perché il sito non può usare le regole; null se può. */
  rulesProblem: z.string().nullable(),
  /** Cache del browser per immagini, stili e script. */
  browser: z.boolean(),
  /** Perché Nyra non può deciderla; null se può. */
  browserProblem: z.string().nullable(),
});
export type SiteCacheResult = z.infer<typeof SiteCacheResult>;

export const SiteConfigResult = z.object({
  nginx: z.string(),
  /** null se il sito non ha un pool suo: non è PHP, o usa l'nginx di sistema. */
  php: z.string().nullable(),
  /** La configurazione di nginx generata da Nyra, in sola lettura. */
  generated: z.string(),
});
export type SiteConfigResult = z.infer<typeof SiteConfigResult>;

export const SiteComposerAction = z.enum(["install", "update"]);
export type SiteComposerAction = z.infer<typeof SiteComposerAction>;

export const SiteComposerResult = z.object({
  /** Perché il sito non può usare Composer, null se può. */
  problem: z.string().nullable(),
  phpVersion: z.string().nullable(),
  /** Null finché Nyra non l'ha scaricato: lo fa al primo uso. */
  version: z.string().nullable(),
  projects: z.array(
    z.object({
      /** Vuoto per la cartella del sito. */
      path: z.string(),
      name: z.string(),
      /** Versione di PHP richiesta, come sta scritta ("^8.2"); vuota se manca. */
      php: z.string(),
      lock: z.boolean(),
      vendor: z.boolean(),
      /** Dipendenze dirette, senza quelle di sviluppo. */
      packages: z.number().int(),
    }),
  ),
  /** Lavoro in corso su questo sito. */
  jobId: PkgJobId.nullable(),
});
export type SiteComposerResult = z.infer<typeof SiteComposerResult>;

export const SiteComposerJob = z.object({
  id: PkgJobId,
  domain: z.string(),
  path: z.string(),
  action: SiteComposerAction,
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type SiteComposerJob = z.infer<typeof SiteComposerJob>;

// ------------------------------------------------------------------ Laravel

/** Ciò che segue "php artisan": lo legge bash, quindi le virgolette valgono. */
export const SiteLaravelCommand = z.string().max(1000).regex(/^[^\x00-\x1f\x7f]*$/, "invalid command");
export const SiteLaravelTask = z.enum(["artisan", "assets"]);
export type SiteLaravelTask = z.infer<typeof SiteLaravelTask>;

/** Il file .env. L'audit registra solo l'esito, mai il contenuto. */
export const SiteLaravelEnvContent = z.string().max(262_144).regex(/^[^\x00]*$/, "invalid content");

export const SiteLaravelQueue = z.object({
  enabled: z.boolean(),
  /** demand: parte ogni minuto e finisce a coda vuota; always: resta acceso. */
  mode: z.enum(["demand", "always"]),
  /** Code in ordine di priorità, separate da virgole; vuoto per quella predefinita. */
  queues: z
    .string()
    .max(255)
    .regex(/^([A-Za-z0-9_][A-Za-z0-9_.:-]*(,[A-Za-z0-9_][A-Za-z0-9_.:-]*)*)?$/, "invalid queues"),
  tries: z.number().int().min(0).max(1000),
  /** Secondi per job, 0 per nessun limite. */
  timeout: z.number().int().min(0).max(86_400),
  /** Oltre questa memoria il worker finisce il job e riparte. */
  memoryMb: z.number().int().min(32).max(65_536),
  maxJobs: z.number().int().min(1).max(1_000_000).nullable(),
  maxTime: z.number().int().min(1).max(604_800).nullable(),
});
export type SiteLaravelQueue = z.infer<typeof SiteLaravelQueue>;

export const SiteLaravelResult = z.object({
  /** Perché il sito non può usare questa scheda, null se può. */
  problem: z.string().nullable(),
  /** Cartella del progetto, vuota per quella del sito; null se non c'è Laravel. */
  path: z.string().nullable(),
  /** Null finché mancano le dipendenze. */
  version: z.string().nullable(),
  phpVersion: z.string().nullable(),
  env: z.object({
    exists: z.boolean(),
    name: z.string(),
    debug: z.boolean(),
    key: z.boolean(),
    queueConnection: z.string(),
  }),
  configCached: z.boolean(),
  maintenance: z.object({
    /** false con APP_MAINTENANCE_DRIVER diverso da file: lo stato non è sul disco. */
    supported: z.boolean(),
    enabled: z.boolean(),
    /** /<secret> fa vedere il sito lo stesso; null per i viewer. */
    secret: z.string().nullable(),
  }),
  horizon: z.boolean(),
  /** Null se nel progetto non c'è niente da compilare. */
  assets: z.object({ install: z.string(), build: z.string(), installed: z.boolean() }).nullable(),
  scheduler: z.object({ enabled: z.boolean(), active: z.boolean(), lastRunAt: z.string().nullable() }),
  queue: SiteLaravelQueue.extend({
    state: z.enum(["stopped", "waiting", "running", "failed"]),
    memoryBytes: z.number().nullable(),
  }),
  jobId: PkgJobId.nullable(),
});
export type SiteLaravelResult = z.infer<typeof SiteLaravelResult>;

export const SiteLaravelJob = z.object({
  id: PkgJobId,
  domain: z.string(),
  task: SiteLaravelTask,
  command: z.string(),
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type SiteLaravelJob = z.infer<typeof SiteLaravelJob>;

export const SiteLaravelCommandsResult = z.object({
  commands: z.array(z.object({ name: z.string(), description: z.string(), usage: z.string() })),
});

export const SiteLaravelFailedResult = z.object({
  /** Job in attesa per ogni coda; -1 se non si può sapere. */
  pending: z.array(z.object({ queue: z.string(), size: z.number().int() })),
  total: z.number().int(),
  /** I più recenti. */
  jobs: z.array(
    z.object({
      id: z.string(),
      name: z.string(),
      connection: z.string(),
      queue: z.string(),
      failedAt: z.string(),
      error: z.string(),
    }),
  ),
});

export const SiteLaravelEnvResult = z.object({
  exists: z.boolean(),
  /** Se .env manca è .env.example. */
  content: z.string(),
  /** Da rimandare con il salvataggio: se intanto il file è cambiato, non riesce. */
  revision: z.string(),
});

export const SiteLaravelLogsResult = z.object({ logs: z.string(), files: z.array(z.string()) });

// ---------------------------------------------------------------- WordPress

/** Un comando di WP-CLI, senza "wp". */
export const SiteWordPressCommand = z.string().min(1).max(1000).regex(/^[^\x00-\x1f\x7f]*$/, "invalid command");
/** Una riga di testo libero, come il titolo del sito. */
export const SiteWordPressText = z.string().min(1).max(200).regex(/^[^\x00-\x1f\x7f]*$/, "invalid text");
/** Finisce in htpasswd e tra gli argomenti di WP-CLI: mai "-" all'inizio o ":". */
export const SiteWordPressUsername = z.string().regex(/^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,59}$/, "invalid username");
export const SiteWordPressPassword = z.string().regex(/^[^\x00-\x1f\x7f]{8,128}$/, "invalid password");
export const SiteWordPressLocale = z.string().regex(/^[a-z]{2,3}(_[A-Za-z0-9]{2,12}){0,2}$/, "invalid locale");
/** Cartella di un plugin o di un tema. */
export const SiteWordPressSlug = z.string().max(200).regex(/^[A-Za-z0-9_][A-Za-z0-9_. -]*$/, "invalid name");
export const SiteWordPressPointId = z.string().regex(/^[a-z0-9]{26}$/, "invalid restore point");
export const SiteWordPressUrl = z
  .string()
  .max(500)
  .regex(/^https?:\/\/[a-z0-9.-]+(\/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*\/?$/, "invalid address");
export const SiteWordPressMeasure = z.enum([
  "wp-config",
  "uploads-php",
  "cache-php",
  "includes-php",
  "sensitive",
  "xmlrpc",
  "authors",
  "hotlink",
  "permissions",
  "keys",
  "file-edit",
  "admin-name",
  "concat",
  "pingbacks",
  "db-prefix",
]);
export type SiteWordPressMeasure = z.infer<typeof SiteWordPressMeasure>;
export const SiteWordPressAuto = z.object({
  /** Li fa Nyra, di notte, con punto di ripristino e controllo; altrimenti WordPress da sé. */
  managed: z.boolean(),
  core: z.enum(["none", "minor", "all"]),
  plugins: z.boolean(),
  themes: z.boolean(),
});
export type SiteWordPressAuto = z.infer<typeof SiteWordPressAuto>;
export const SiteWordPressDebug = z.object({
  enabled: z.boolean(),
  log: z.boolean(),
  display: z.boolean(),
  scripts: z.boolean(),
  queries: z.boolean(),
});
export type SiteWordPressDebug = z.infer<typeof SiteWordPressDebug>;

const SiteWordPressExtension = z.object({
  slug: z.string(),
  name: z.string(),
  version: z.string(),
  active: z.boolean(),
  /** Solo i temi: quello attivo dipende da lui. */
  parent: z.boolean(),
  update: z.string().nullable(),
});

export const SiteWordPressInfo = z.object({
  version: z.string(),
  title: z.string(),
  url: z.string(),
  home: z.string(),
  locale: z.string(),
  multisite: z.boolean(),
  core: z.object({ minor: z.string().nullable(), major: z.string().nullable() }),
  plugins: z.array(SiteWordPressExtension),
  themes: z.array(SiteWordPressExtension),
  /** Vuoto per chi non è admin. */
  admins: z.array(z.object({ id: z.number().int(), login: z.string(), email: z.string() })),
  maintenance: z.boolean(),
  indexing: z.boolean(),
  debug: SiteWordPressDebug,
  cronDisabled: z.boolean(),
  updaterDisabled: z.boolean(),
  /** Plugin che WordPress aggiorna da sé. */
  automaticPlugins: z.number().int(),
  database: z.object({ name: z.string(), host: z.string(), prefix: z.string() }),
  pages: z.array(z.string()),
  safe: z.record(z.string(), z.boolean()),
});
export type SiteWordPressInfo = z.infer<typeof SiteWordPressInfo>;

export const SiteWordPressResult = z.object({
  problem: z.string().nullable(),
  /** Cartella di WordPress nel sito; null se non c'è. */
  path: z.string().nullable(),
  version: z.string(),
  /** Operazione in corso. */
  jobId: z.string().nullable(),
  /** Perché WordPress non si riesce a leggere. */
  error: z.string().nullable(),
  info: SiteWordPressInfo.nullable(),
  measures: z.array(
    z.object({
      id: SiteWordPressMeasure,
      active: z.boolean(),
      basic: z.boolean(),
      revert: z.boolean(),
      problem: z.string(),
    }),
  ),
  points: z.array(
    z.object({
      id: SiteWordPressPointId,
      createdAt: z.string(),
      reason: z.string(),
      version: z.string(),
      files: z.string(),
      database: z.string(),
    }),
  ),
  protectUser: z.string().nullable(),
  /** wp-cron è un'attività di Nyra. */
  cron: z.boolean(),
  auto: SiteWordPressAuto,
  autoError: z.string().nullable(),
  checkedAt: z.string().nullable(),
  /** Il suo database non è collegato al sito: niente punti di ripristino. */
  unlinked: z.boolean(),
});
export type SiteWordPressResult = z.infer<typeof SiteWordPressResult>;

export const SiteWordPressListResult = z.object({
  sites: z.array(
    z.object({
      domain: SiteDomain,
      title: z.string(),
      version: z.string(),
      core: z.boolean(),
      plugins: z.number().int(),
      themes: z.number().int(),
      checkedAt: z.string().nullable(),
      error: z.string().nullable(),
      autoError: z.string().nullable(),
      jobId: z.string().nullable(),
      managed: z.boolean(),
      enabled: z.boolean(),
    }),
  ),
});
export type SiteWordPressListResult = z.infer<typeof SiteWordPressListResult>;

export const SiteWordPressSearchResult = z.object({
  results: z.array(
    z.object({
      name: z.string(),
      slug: z.string(),
      version: z.string(),
      /** Da 0 a 100. */
      rating: z.unknown(),
      active_installs: z.unknown(),
    }),
  ),
});
export type SiteWordPressSearchResult = z.infer<typeof SiteWordPressSearchResult>;

// --------------------------------------------------------------------- cron

export const SiteCronId = z.string().regex(/^[a-z0-9]{8}$/, "invalid cron id");
export const SiteCronName = z.string().regex(/^[^\x00-\x20\x7f][^\x00-\x1f\x7f]{0,63}$/, "invalid cron name");
/** Cinque campi o una scorciatoia come @daily: il significato lo controlla l'agent. */
export const SiteCronSchedule = z.string().max(200).regex(/^[A-Za-z0-9@*,/ -]+$/, "invalid schedule");
/** Una o più righe di bash. */
export const SiteCronCommand = z.string().min(1).max(8192).regex(/^[^\x00-\x08\x0b-\x1f\x7f]*$/, "invalid command");

export const SiteCronListResult = z.object({
  /** Perché il sito non può averne, null se può. */
  problem: z.string().nullable(),
  /** Il fuso orario del server, che vale per gli orari. */
  timezone: z.string(),
  jobs: z.array(
    z.object({
      id: SiteCronId,
      name: z.string(),
      schedule: z.string(),
      /** Può contenere password: null per chi non è admin. */
      command: z.string().nullable(),
      enabled: z.boolean(),
      running: z.boolean(),
      nextRunAt: z.string().nullable(),
      lastStartedAt: z.string().nullable(),
      lastFinishedAt: z.string().nullable(),
      /** Null se non è mai finita. */
      lastSuccess: z.boolean().nullable(),
      /** Codice di uscita, segnale o "timeout"; vuoto se è riuscita. */
      lastError: z.string(),
    }),
  ),
});
export type SiteCronListResult = z.infer<typeof SiteCronListResult>;

// -------------------------------------------------------------- statistiche

export const SiteStatsRange = z.enum(["24h", "7d", "30d"]);
export type SiteStatsRange = z.infer<typeof SiteStatsRange>;

const SiteStatsServer = {
  cores: z.number().int(),
  /** RAM del server, 0 se non si può leggere. */
  totalMemoryBytes: z.number(),
  /** False se i processi del sito non si distinguono da quelli degli altri. */
  resources: z.boolean(),
  /** Quanti processi PHP può avere insieme; null se non si contano. */
  phpLimit: z.number().int().nullable(),
  /** Limite di memoria dell'app Node.js, null se non c'è. */
  memoryLimitBytes: z.number().nullable(),
};

const SiteStatsTop = z.array(
  z.object({ name: z.string(), requests: z.number().int(), averageMs: z.number().nullable() }),
);

export const SiteStatsLiveResult = z.object({
  ...SiteStatsServer,
  /** Secondi di ogni punto di traffic. */
  step: z.number().int(),
  /** I punti senza richieste ci sono lo stesso; at è in secondi. */
  traffic: z.array(
    z.object({ at: z.number(), requests: z.number().int(), errors: z.number().int(), bytes: z.number() }),
  ),
  /** Comincia quando qualcuno apre la pagina. */
  usage: z.array(
    z.object({
      at: z.number(),
      /** Percentuale di tutto il server. */
      cpuPercent: z.number(),
      memoryBytes: z.number(),
      php: z.number().int(),
    }),
  ),
  /** Il resto riguarda gli ultimi cinque minuti. */
  requests: z.number().int(),
  averageMs: z.number().nullable(),
  statuses: z.array(z.object({ status: z.number().int(), requests: z.number().int() })),
  pages: SiteStatsTop,
  visitors: SiteStatsTop,
});
export type SiteStatsLiveResult = z.infer<typeof SiteStatsLiveResult>;

/** Mancano i siti appena creati, finché non ci sono due letture. */
export const SiteStatsUsageResult = z.object({
  cores: z.number().int(),
  totalMemoryBytes: z.number(),
  sites: z.array(
    z.object({
      domain: z.string(),
      /** Percentuale di tutto il server, media dell'ultimo minuto; null se il sito non ha un utente suo. */
      cpuPercent: z.number().nullable(),
      memoryBytes: z.number().nullable(),
      /** Pagine servite negli ultimi cinque minuti, senza immagini e altri file. */
      pages: z.number().int(),
      /** Il loro tempo medio di risposta, null se non ce ne sono. */
      averageMs: z.number().nullable(),
      /** Limite di memoria dell'app Node.js, null se non c'è. */
      memoryLimitBytes: z.number().nullable(),
    }),
  ),
});
export type SiteStatsUsageResult = z.infer<typeof SiteStatsUsageResult>;

/** Pagine servite dal sito o dalla cache di nginx, senza immagini e altri file. */
export const SiteCacheStatsResult = z.object({
  step: z.number().int(),
  points: z.array(z.object({ at: z.number(), cached: z.number().int(), site: z.number().int() })),
  hit: z.number().int(),
  /** Tra le hit, le copie scadute: il sito era in errore o la copia si stava aggiornando. */
  stale: z.number().int(),
  miss: z.number().int(),
  /** Ammesse dalle regole, ma il sito non le lascia salvare. */
  refused: z.number().int(),
  /** Il visitatore ha un cookie. */
  visitor: z.number().int(),
  /** Senza una regola, o escluse. */
  uncovered: z.number().int(),
  /** Moduli, richieste di script, accessi con password. */
  other: z.number().int(),
  hitMs: z.number().nullable(),
  /** Le pagine di miss e refused. */
  siteMs: z.number().nullable(),
});
export type SiteCacheStatsResult = z.infer<typeof SiteCacheStatsResult>;

export const SiteStatsHistoryResult = z.object({
  ...SiteStatsServer,
  step: z.number().int(),
  points: z.array(
    z.object({
      at: z.number(),
      requests: z.number().int(),
      bytes: z.number(),
      clientErrors: z.number().int(),
      serverErrors: z.number().int(),
      averageMs: z.number().nullable(),
      cpuPercent: z.number(),
      memoryBytes: z.number(),
      phpPeak: z.number().int(),
      /** Secondi passati con tutti i processi PHP occupati. */
      limitedSeconds: z.number().int(),
    }),
  ),
});
export type SiteStatsHistoryResult = z.infer<typeof SiteStatsHistoryResult>;
