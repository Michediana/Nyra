import { z } from "zod";
import { PkgJobId, PkgJobState } from "./catalog.js";

export const SystemPackage = z.object({
  name: z.string(),
  /** null se il pacchetto è nuovo, come succede a ogni kernel. */
  current: z.string().nullable(),
  next: z.string(),
  security: z.boolean(),
});
export type SystemPackage = z.infer<typeof SystemPackage>;

export const SystemUpdatesJob = z.object({
  id: PkgJobId,
  kind: z.enum(["check", "install"]),
  state: PkgJobState,
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
});
export type SystemUpdatesJob = z.infer<typeof SystemUpdatesJob>;

export const SystemUpdatesResult = z.object({
  /** false se questo sistema non usa apt o dnf: message dice perché. */
  supported: z.boolean(),
  message: z.string().nullable(),
  /** apt o dnf non riesce a dire cosa c'è da aggiornare. */
  error: z.string().nullable(),
  /** Prima quelli di sicurezza. */
  packages: z.array(SystemPackage),
  /** Quanti pacchetti apt per ora non aggiorna, per esempio perché distribuiti a scaglioni. */
  held: z.number().int(),
  /** Ultima lettura riuscita degli elenchi, null se non si sa. */
  checkedAt: z.string().nullable(),
  rebootRequired: z.boolean(),
  rebootPackages: z.array(z.string()),
  /** L'ultimo lavoro avviato, anche se è finito. */
  job: SystemUpdatesJob.nullable(),
});
export type SystemUpdatesResult = z.infer<typeof SystemUpdatesResult>;
