import { z } from "zod";
import { ServiceState } from "./catalog.js";

/** Famiglie di catalogo interrogabili come istanze database. */
export const DbEngine = z.enum(["mariadb", "mysql", "redis", "mongodb"]);
export type DbEngine = z.infer<typeof DbEngine>;

export const DbDatabaseInfo = z.object({
  name: z.string(),
  /** Tabelle (SQL), chiavi (Redis) o collezioni (MongoDB); null se ignoto. */
  objectCount: z.number().nullable(),
  sizeBytes: z.number().nullable(),
});
export type DbDatabaseInfo = z.infer<typeof DbDatabaseInfo>;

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
  .regex(/^(mariadb|mysql|mongodb|redis)@\d{1,4}(\.\d{1,4})?$/, "invalid instance");

/** Id di un backup, da db.backup.list. L'agent lo cerca tra quelli esistenti. */
export const DbBackupId = z.string().min(1).max(400);

export const DbBackup = z.object({
  id: DbBackupId,
  instanceId: z.string(),
  engine: DbEngine,
  series: z.string(),
  /** null: tutta l'istanza (Redis). */
  database: z.string().nullable(),
  sizeBytes: z.number(),
  createdAt: z.string(),
  /** restore: copia di sicurezza fatta prima di un ripristino. */
  origin: z.enum(["manual", "scheduled", "restore"]),
});
export type DbBackup = z.infer<typeof DbBackup>;

/** Backup giornaliero di tutti i database di un'istanza. */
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

export const DbBackupListResult = z.object({
  /** Dal più recente. */
  backups: z.array(DbBackup),
  schedules: z.array(DbBackupSchedule),
  /** Fuso orario del server, come "CET". */
  timeZone: z.string(),
});
export type DbBackupListResult = z.infer<typeof DbBackupListResult>;

/** Un pezzo del file: il server lo chiede finché non arriva a sizeBytes. */
export const DbBackupReadResult = z.object({
  sizeBytes: z.number(),
  contentBase64: z.string(),
});
export type DbBackupReadResult = z.infer<typeof DbBackupReadResult>;
