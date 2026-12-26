import { z } from "zod";
import { PkgJobId, PkgJobState } from "./catalog.js";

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
 * con apache e openlitespeed le passa a quel server, che legge i .htaccess.
 * Non vale per i siti proxy e Node.js. */
export const SiteEngine = z.enum(["nginx", "apache", "openlitespeed"]);
export type SiteEngine = z.infer<typeof SiteEngine>;

export const SiteLetsencryptEmail = z
  .string()
  .max(255)
  .regex(/^[^\s@]+@[^\s@]+\.[^\s@]+$/, "invalid email");

export const SiteSslMode = z.enum(["none", "letsencrypt", "manual"]);
export type SiteSslMode = z.infer<typeof SiteSslMode>;

/** Configurazione TLS del sito. Con "letsencrypt" i percorsi vengono impostati
 * dall'agent dopo l'emissione (site.ssl.issue); con "manual" li indica
 * l'utente. Il vhost 443 viene generato solo quando i file esistono davvero. */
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

export const Site = z.object({
  domain: SiteDomain,
  aliases: z.array(SiteDomain),
  kind: SiteKind,
  phpVersion: SitePhpVersion.nullable(),
  proxyPort: z.number().int().nullable(),
  nodeVersion: SiteNodeVersion.nullable(),
  startCommand: SiteStartCommand.nullable(),
  engine: SiteEngine,
  ssl: SiteSsl,
  /** true quando i file del certificato esistono sul disco: solo allora il
   * vhost espone anche la porta 443. */
  certificateReady: z.boolean(),
  /** Document root sul filesystem reale (informativo per la UI). */
  root: z.string(),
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
  sites: z.array(Site),
  /** Versioni di PHP che un sito può usare, dalla più recente. */
  phpVersions: z.array(SitePhpVersion),
  /** Serie di Node.js che un sito può usare, dalla più recente. */
  nodeVersions: z.array(SiteNodeVersion),
  /** Server installati che si possono mettere dietro nginx. */
  engines: z.array(SiteEngine),
});
export type SiteListResult = z.infer<typeof SiteListResult>;

/** Esito di una mutazione: warning non nullo quando la configurazione è stata
 * scritta ma nginx non ha potuto ricaricarla (es. servizio fermo). */
export const SiteMutateResult = z.object({
  warning: z.string().nullable(),
});
export type SiteMutateResult = z.infer<typeof SiteMutateResult>;

/** L'emissione di un certificato (certbot) può impiegare tempo: gira come job
 * asincrono nell'agent con polling, come i job pkg e docker. */
export const SiteJobKind = z.enum(["ssl.issue"]);
export type SiteJobKind = z.infer<typeof SiteJobKind>;

export const SiteJob = z.object({
  id: PkgJobId,
  kind: SiteJobKind,
  domain: SiteDomain,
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
