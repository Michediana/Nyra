import { z } from "zod";
import { AppId, ServiceState } from "./catalog.js";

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
  appId: AppId,
  name: z.string(),
  version: z.string().nullable(),
  serviceState: ServiceState.nullable(),
  ok: z.boolean(),
  error: z.string().nullable(),
  databases: z.array(DbDatabaseInfo),
});
export type DbInstance = z.infer<typeof DbInstance>;

export const DbInstancesResult = z.object({
  instances: z.array(DbInstance),
});
export type DbInstancesResult = z.infer<typeof DbInstancesResult>;
