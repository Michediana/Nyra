import { z } from "zod";
import { ServiceState } from "./catalog.js";

/** Famiglie di catalogo interrogabili come istanze database. */
export const DbEngine = z.enum(["mariadb", "mysql", "postgresql", "redis", "mongodb"]);
export type DbEngine = z.infer<typeof DbEngine>;

export const DbDatabaseInfo = z.object({
  name: z.string(),
  /** Tabelle (SQL), chiavi (Redis) o collezioni (MongoDB); null se ignoto. */
  objectCount: z.number().nullable(),
  sizeBytes: z.number().nullable(),
  /** Del programma stesso, non creato dall'utente. */
  system: z.boolean(),
});
export type DbDatabaseInfo = z.infer<typeof DbDatabaseInfo>;

export const DbUser = z.object({
  name: z.string(),
  /** Da dove può entrare (SQL) o database in cui è definito (MongoDB). */
  scope: z.string(),
  databases: z.array(z.string()),
  allDatabases: z.boolean(),
  /** Si può modificare dal pannello. */
  managed: z.boolean(),
});
export type DbUser = z.infer<typeof DbUser>;

/** Un engine installato con l'elenco dei suoi database. L'interrogazione può
 * fallire anche con l'engine installato (servizio fermo, auth): in quel caso
 * ok=false e error spiega, senza far fallire l'intera operazione. */
export const DbInstance = z.object({
  engine: DbEngine,
  /** Id di catalogo ("redis") o di un'istanza sotto /nyra ("mariadb@11.4"). */
  appId: z.string(),
  name: z.string(),
  version: z.string().nullable(),
  serviceState: ServiceState.nullable(),
  /** Installata sotto /nyra: solo di queste Nyra fa i backup. */
  managed: z.boolean(),
  ok: z.boolean(),
  error: z.string().nullable(),
  /** Solo per le istanze sotto /nyra. */
  port: z.number().int().nullable(),
  users: z.array(DbUser),
  databases: z.array(DbDatabaseInfo),
});
export type DbInstance = z.infer<typeof DbInstance>;

export const DbInstancesResult = z.object({
  instances: z.array(DbInstance),
});
export type DbInstancesResult = z.infer<typeof DbInstancesResult>;

/** Un'istanza database sotto /nyra: "mysql@8.4". */
export const DbInstanceId = z
  .string()
  .regex(/^(mariadb|mysql|postgresql|mongodb|redis)@\d{1,4}(\.\d{1,4})?$/, "invalid instance");

/** Istanze in cui Nyra crea database e utenti: in Redis i database sono numerati. */
export const DbManagedInstanceId = DbInstanceId.regex(/^(mariadb|mysql|postgresql|mongodb)@/, "invalid instance");

export const DbNewDatabaseName = z.string().regex(/^[A-Za-z0-9_][A-Za-z0-9_-]{0,62}$/, "invalid database name");
/** 32 è il massimo di MySQL. */
export const DbNewUsername = z.string().regex(/^[A-Za-z0-9_][A-Za-z0-9_-]{0,31}$/, "invalid username");
export const DbPassword = z.string().regex(/^[^\x00-\x1f\x7f]{8,128}$/, "invalid password");
/** Nome già esistente, creato anche fuori da Nyra: l'agent lo cerca tra quelli presenti. */
export const DbExistingName = z.string().min(1).max(255);

/** Cosa si può salvare: un'istanza database, o "files@example.com", i file di un sito. */
export const DbBackupSourceId = z
  .string()
  .max(300)
  .regex(
    /^((mariadb|mysql|postgresql|mongodb|redis)@\d{1,4}(\.\d{1,4})?|files@[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*)$/,
    "invalid source",
  );

/** Id di un backup, da db.backup.list. L'agent lo cerca tra quelli esistenti. */
export const DbBackupId = z.string().min(1).max(400);

export const DbBackup = z.object({
  id: DbBackupId,
  instanceId: z.string(),
  /** files: i file di un sito, e series è il suo dominio. */
  engine: z.enum([...DbEngine.options, "files"]),
  series: z.string(),
  /** null: tutta l'istanza (Redis) o tutti i file. */
  database: z.string().nullable(),
  sizeBytes: z.number(),
  createdAt: z.string(),
  /** restore, delete: fatto prima di un ripristino o di un'eliminazione. wordpress: un punto di ripristino. */
  origin: z.enum(["manual", "scheduled", "restore", "delete", "wordpress"]),
  /** È su questo server. */
  local: z.boolean(),
  /** Ce n'è una copia fuori, secondo l'ultimo elenco letto. */
  remote: z.boolean(),
});
export type DbBackup = z.infer<typeof DbBackup>;

/** Backup giornaliero di tutti i database di un'istanza, o dei file di un sito. */
export const DbBackupSchedule = z.object({
  instanceId: z.string(),
  enabled: z.boolean(),
  /** Nel fuso orario del server. */
  hour: z.number().int().min(0).max(23),
  /** Quanti backup pianificati tenere per ogni database. */
  keep: z.number().int().min(1).max(365),
  since: z.string(),
  lastSuccess: z.string().nullable(),
  lastAttempt: z.string().nullable(),
  lastError: z.string().nullable(),
});
export type DbBackupSchedule = z.infer<typeof DbBackupSchedule>;

/** Cartella di destinazione: niente "." o "..", con SFTP può essere assoluta. */
const RemoteFolder = z
  .string()
  .max(200)
  .regex(/^\/?[A-Za-z0-9_][A-Za-z0-9._-]*(\/[A-Za-z0-9_][A-Za-z0-9._-]*)*$/, "invalid folder");
/** Backup pianificati da tenere per ogni database; 0: tutti. */
const RemoteKeep = z.number().int().min(0).max(3650);
const RemoteText = z.string().regex(/^[^\x00-\x1f\x7f]{1,512}$/, "invalid value");

/** Un segreto che manca resta quello di prima, se il server e l'utente non cambiano. */
export const DbBackupRemoteSettings = z.discriminatedUnion("kind", [
  z.object({
    kind: z.literal("s3"),
    folder: RemoteFolder,
    keep: RemoteKeep,
    endpoint: z.string().max(300).regex(/^https?:\/\/[A-Za-z0-9.-]+(:\d{1,5})?\/?$/, "invalid endpoint"),
    region: z.string().regex(/^[A-Za-z0-9-]{1,64}$/, "invalid region"),
    bucket: z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._-]{1,62}$/, "invalid bucket"),
    accessKey: z.string().regex(/^[^\s\x00-\x1f\x7f\/,=]{1,256}$/, "invalid access key"),
    secretKey: RemoteText.optional(),
  }),
  z.object({
    kind: z.literal("sftp"),
    folder: RemoteFolder,
    keep: RemoteKeep,
    host: z.string().max(253).regex(/^[A-Za-z0-9][A-Za-z0-9.:_-]*$/, "invalid host"),
    port: z.number().int().min(1).max(65535),
    username: RemoteText,
    auth: z.enum(["password", "key"]),
    password: RemoteText.optional(),
    /** Confermata dall'utente: "ssh-ed25519 SHA256:…". */
    hostKey: z.string().max(200).optional(),
  }),
]);
export type DbBackupRemoteSettings = z.infer<typeof DbBackupRemoteSettings>;

/** Se la chiave del server SFTP non è quella attesa, saved è false e hostKey è da
 * confermare rimandandola. */
export const DbBackupRemoteSetResult = z.object({
  saved: z.boolean(),
  hostKey: z.string().nullable(),
  jobId: z.string().nullable(),
});
export type DbBackupRemoteSetResult = z.infer<typeof DbBackupRemoteSetResult>;

/** La destinazione, senza segreti. I campi dell'altro tipo sono vuoti. */
export const DbBackupRemote = z.object({
  kind: z.enum(["s3", "sftp"]),
  folder: z.string(),
  keep: z.number(),
  endpoint: z.string(),
  region: z.string(),
  bucket: z.string(),
  /** Come username, solo per gli admin. */
  accessKey: z.string(),
  host: z.string(),
  port: z.number(),
  username: z.string(),
  hostKey: z.string(),
  auth: z.enum(["password", "key"]),
  /** L'elenco delle copie è stato letto dall'avvio dell'agent. */
  known: z.boolean(),
  lastSuccess: z.string().nullable(),
  lastAttempt: z.string().nullable(),
  lastError: z.string().nullable(),
});
export type DbBackupRemote = z.infer<typeof DbBackupRemote>;

export const DbBackupListResult = z.object({
  /** Dal più recente. */
  backups: z.array(DbBackup),
  schedules: z.array(DbBackupSchedule),
  /** Fuso orario del server, come "CET". */
  timeZone: z.string(),
  remote: DbBackupRemote.nullable(),
});
export type DbBackupListResult = z.infer<typeof DbBackupListResult>;

/** Un pezzo del file: il server lo chiede finché non arriva a sizeBytes. */
export const DbBackupReadResult = z.object({
  sizeBytes: z.number(),
  contentBase64: z.string(),
});
export type DbBackupReadResult = z.infer<typeof DbBackupReadResult>;
