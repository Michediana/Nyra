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
  "mysql8.0",
  "mysql8.4",
  "mariadb10.11",
  "mariadb11.4",
  "mariadb11.8",
  "redis",
  "mongodb7.0",
  "mongodb8.0",
] as const;

export const AppId = z.enum(APP_IDS);
export type AppId = z.infer<typeof AppId>;

export const AppCategory = z.enum(["webserver", "php", "database"]);
export type AppCategory = z.infer<typeof AppCategory>;

export type AppCatalogEntry = {
  id: AppId;
  name: string;
  /** Gruppo di appartenenza: le voci con la stessa family sono versioni
   * alternative della stessa applicazione (es. "php", "mariadb"). */
  family: string;
  /** Nome del gruppo mostrato sulla card (es. "PHP (FPM)", "MariaDB"). */
  familyName: string;
  /** Etichetta mostrata nel selettore versioni (null per app mono-versione). */
  versionLabel: string | null;
  description: string;
  category: AppCategory;
  /** Unit systemd associata (null per app senza servizio gestibile). */
  serviceName: string | null;
};

function phpEntry(version: "8.1" | "8.2" | "8.3" | "8.4"): AppCatalogEntry {
  return {
    id: `php${version}`,
    name: `PHP ${version} (FPM)`,
    family: "php",
    familyName: "PHP (FPM)",
    versionLabel: version,
    description:
      "Runtime PHP con FPM: più versioni possono convivere in parallelo sullo stesso server.",
    category: "php",
    serviceName: `php${version}-fpm`,
  };
}

function mysqlEntry(version: "8.0" | "8.4", label: string): AppCatalogEntry {
  return {
    id: `mysql${version}`,
    name: `MySQL ${label}`,
    family: "mysql",
    familyName: "MySQL",
    versionLabel: label,
    description:
      "Database relazionale di Oracle, installato dal repository ufficiale repo.mysql.com. Alternativo a MariaDB: non installarli entrambi.",
    category: "database",
    serviceName: "mysql",
  };
}

function mariadbEntry(version: "10.11" | "11.4" | "11.8", label: string): AppCatalogEntry {
  return {
    id: `mariadb${version}`,
    name: `MariaDB ${label}`,
    family: "mariadb",
    familyName: "MariaDB",
    versionLabel: label,
    description:
      "Fork community di MySQL, compatibile drop-in, installato dal repository ufficiale deb.mariadb.org. Alternativo a MySQL.",
    category: "database",
    serviceName: "mariadb",
  };
}

function mongodbEntry(version: "7.0" | "8.0"): AppCatalogEntry {
  return {
    id: `mongodb${version}`,
    name: `MongoDB ${version}`,
    family: "mongodb",
    familyName: "MongoDB",
    versionLabel: version,
    description:
      "Database documentale NoSQL, installato dal repository ufficiale MongoDB (mongodb-org).",
    category: "database",
    serviceName: "mongod",
  };
}

/** Catalogo statico condiviso: i metadati di presentazione vivono qui, le
 * recipe di installazione (pacchetti apt, repository) vivono nell'agent.
 * Le voci con la stessa family sono versioni alternative della stessa app:
 * la UI le raggruppa in una card sola con un selettore di versione. */
export const APP_CATALOG: readonly AppCatalogEntry[] = [
  {
    id: "nginx",
    name: "Nginx",
    family: "nginx",
    familyName: "Nginx",
    versionLabel: null,
    description:
      "Reverse proxy e web server ad alte prestazioni. È il front-end consigliato davanti ad Apache o OpenLiteSpeed.",
    category: "webserver",
    serviceName: "nginx",
  },
  {
    id: "apache",
    name: "Apache HTTP Server",
    family: "apache",
    familyName: "Apache HTTP Server",
    versionLabel: null,
    description:
      "Web server versatile con supporto .htaccess, ideale come backend PHP dietro Nginx.",
    category: "webserver",
    serviceName: "apache2",
  },
  {
    id: "openlitespeed",
    name: "OpenLiteSpeed",
    family: "openlitespeed",
    familyName: "OpenLiteSpeed",
    versionLabel: null,
    description:
      "Web server event-driven con cache integrata (LSCache), alternativa ad Apache come backend PHP.",
    category: "webserver",
    serviceName: "lsws",
  },
  phpEntry("8.1"),
  phpEntry("8.2"),
  phpEntry("8.3"),
  phpEntry("8.4"),
  mysqlEntry("8.0", "8.0"),
  mysqlEntry("8.4", "8.4 LTS"),
  mariadbEntry("10.11", "10.11 LTS"),
  mariadbEntry("11.4", "11.4 LTS"),
  mariadbEntry("11.8", "11.8 LTS"),
  {
    id: "redis",
    name: "Redis",
    family: "redis",
    familyName: "Redis",
    versionLabel: null,
    description: "Store chiave-valore in-memory per cache, code e sessioni.",
    category: "database",
    serviceName: "redis-server",
  },
  mongodbEntry("7.0"),
  mongodbEntry("8.0"),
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
