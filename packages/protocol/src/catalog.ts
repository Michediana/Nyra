import { z } from "zod";

/** Identificatori del catalogo applicazioni. Il client non può mai indicare
 * nomi di pacchetto arbitrari: ogni operazione pkg.* riferisce solo questi id,
 * e l'agent li traduce in pacchetti/repository tramite le proprie recipe. */
export const APP_IDS = [
  "nginx",
  "apache",
  "openlitespeed",
  "php8.1",
  "php8.2",
  "php8.3",
  "php8.4",
  "mysql",
  "mariadb",
  "redis",
  "mongodb",
] as const;

export const AppId = z.enum(APP_IDS);
export type AppId = z.infer<typeof AppId>;

export const AppCategory = z.enum(["webserver", "php", "database"]);
export type AppCategory = z.infer<typeof AppCategory>;

export type AppCatalogEntry = {
  id: AppId;
  name: string;
  description: string;
  category: AppCategory;
  /** Unit systemd associata (null per app senza servizio gestibile). */
  serviceName: string | null;
};

/** Catalogo statico condiviso: i metadati di presentazione vivono qui, le
 * recipe di installazione (pacchetti apt, repository) vivono nell'agent. */
export const APP_CATALOG: readonly AppCatalogEntry[] = [
  {
    id: "nginx",
    name: "Nginx",
    description:
      "Reverse proxy e web server ad alte prestazioni. È il front-end consigliato davanti ad Apache o OpenLiteSpeed.",
    category: "webserver",
    serviceName: "nginx",
  },
  {
    id: "apache",
    name: "Apache HTTP Server",
    description:
      "Web server versatile con supporto .htaccess, ideale come backend PHP dietro Nginx.",
    category: "webserver",
    serviceName: "apache2",
  },
  {
    id: "openlitespeed",
    name: "OpenLiteSpeed",
    description:
      "Web server event-driven con cache integrata (LSCache), alternativa ad Apache come backend PHP.",
    category: "webserver",
    serviceName: "lsws",
  },
  {
    id: "php8.1",
    name: "PHP 8.1 (FPM)",
    description: "Runtime PHP 8.1 con FPM, installabile in parallelo alle altre versioni.",
    category: "php",
    serviceName: "php8.1-fpm",
  },
  {
    id: "php8.2",
    name: "PHP 8.2 (FPM)",
    description: "Runtime PHP 8.2 con FPM, installabile in parallelo alle altre versioni.",
    category: "php",
    serviceName: "php8.2-fpm",
  },
  {
    id: "php8.3",
    name: "PHP 8.3 (FPM)",
    description: "Runtime PHP 8.3 con FPM, installabile in parallelo alle altre versioni.",
    category: "php",
    serviceName: "php8.3-fpm",
  },
  {
    id: "php8.4",
    name: "PHP 8.4 (FPM)",
    description: "Runtime PHP 8.4 con FPM, installabile in parallelo alle altre versioni.",
    category: "php",
    serviceName: "php8.4-fpm",
  },
  {
    id: "mysql",
    name: "MySQL",
    description:
      "Database relazionale di Oracle. Alternativo a MariaDB: non installarli entrambi. Non disponibile nei repository Debian.",
    category: "database",
    serviceName: "mysql",
  },
  {
    id: "mariadb",
    name: "MariaDB",
    description:
      "Fork community di MySQL, compatibile drop-in ed è il default su Debian. Alternativo a MySQL.",
    category: "database",
    serviceName: "mariadb",
  },
  {
    id: "redis",
    name: "Redis",
    description: "Store chiave-valore in-memory per cache, code e sessioni.",
    category: "database",
    serviceName: "redis-server",
  },
  {
    id: "mongodb",
    name: "MongoDB",
    description:
      "Database documentale NoSQL, installato dal repository ufficiale MongoDB (mongodb-org).",
    category: "database",
    serviceName: "mongod",
  },
];

export const PkgAction = z.enum(["install", "upgrade", "remove"]);
export type PkgAction = z.infer<typeof PkgAction>;

export const ServiceState = z.enum(["active", "inactive", "failed", "unknown"]);
export type ServiceState = z.infer<typeof ServiceState>;

export const AppStatus = z.object({
  id: AppId,
  /** false quando l'app non è installabile sul gestore pacchetti corrente
   * (es. OpenLiteSpeed non ha una formula Homebrew su macOS). */
  available: z.boolean(),
  installed: z.boolean(),
  installedVersion: z.string().nullable(),
  candidateVersion: z.string().nullable(),
  updateAvailable: z.boolean(),
  /** null quando l'app non è installata o non ha un servizio. */
  serviceState: ServiceState.nullable(),
});
export type AppStatus = z.infer<typeof AppStatus>;

export const PkgStatusResult = z.object({
  /** false quando la piattaforma non ha un gestore pacchetti supportato. */
  supported: z.boolean(),
  platformMessage: z.string().nullable(),
  apps: z.array(AppStatus),
});
export type PkgStatusResult = z.infer<typeof PkgStatusResult>;

export const PkgJobState = z.enum(["running", "success", "error"]);
export type PkgJobState = z.infer<typeof PkgJobState>;

export const PkgJobId = z.string().min(1).max(64);

export const PkgJob = z.object({
  id: PkgJobId,
  appId: AppId,
  action: PkgAction,
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type PkgJob = z.infer<typeof PkgJob>;

export const PkgApplyResult = z.object({
  jobId: PkgJobId,
});
export type PkgApplyResult = z.infer<typeof PkgApplyResult>;
