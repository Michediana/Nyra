import { z } from "zod";
import { PkgJobState } from "./catalog.js";

/** Nome o id di container/volume: niente spazi né metacaratteri, e il primo
 * carattere alfanumerico impedisce che venga interpretato come flag CLI. */
export const DockerName = z
  .string()
  .min(1)
  .max(128)
  .regex(/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/, "invalid docker name");

/** Riferimento a un'immagine (repository[:tag][@digest]), eventualmente con
 * registry. Stessa logica: charset ristretto e primo carattere alfanumerico. */
export const DockerImageRef = z
  .string()
  .min(1)
  .max(255)
  .regex(/^[a-zA-Z0-9][a-zA-Z0-9_.\-/:@]*$/, "invalid image reference");

/** Nome di un progetto compose gestito dal pannello: diventa una directory
 * sotto la compose root dell'agent e il project name (-p) di docker compose. */
export const ComposeProjectName = z
  .string()
  .min(1)
  .max(64)
  .regex(/^[a-z0-9][a-z0-9_-]*$/, "invalid compose project name");

export const MAX_COMPOSE_FILE_BYTES = 256 * 1024;

export const DockerContainerAction = z.enum(["start", "stop", "restart", "remove"]);
export type DockerContainerAction = z.infer<typeof DockerContainerAction>;

export const ComposeAction = z.enum(["up", "down", "restart", "pull"]);
export type ComposeAction = z.infer<typeof ComposeAction>;

export const DockerInfoResult = z.object({
  installed: z.boolean(),
  daemonRunning: z.boolean(),
  version: z.string().nullable(),
  composeAvailable: z.boolean(),
  message: z.string().nullable(),
  /** Registry configurati nel daemon (index config), es. "docker.io". */
  registries: z.array(z.string()).default([]),
});
export type DockerInfoResult = z.infer<typeof DockerInfoResult>;

export const DockerContainer = z.object({
  id: z.string(),
  name: z.string(),
  image: z.string(),
  state: z.string(),
  status: z.string(),
  ports: z.string(),
  createdAt: z.string(),
});
export type DockerContainer = z.infer<typeof DockerContainer>;

export const DockerContainerListResult = z.object({
  containers: z.array(DockerContainer),
});
export type DockerContainerListResult = z.infer<typeof DockerContainerListResult>;

export const DockerContainerLogsResult = z.object({
  logs: z.string(),
});
export type DockerContainerLogsResult = z.infer<typeof DockerContainerLogsResult>;

export const DockerImage = z.object({
  id: z.string(),
  repository: z.string(),
  tag: z.string(),
  size: z.string(),
  createdSince: z.string(),
});
export type DockerImage = z.infer<typeof DockerImage>;

export const DockerImageListResult = z.object({
  images: z.array(DockerImage),
});
export type DockerImageListResult = z.infer<typeof DockerImageListResult>;

export const DockerVolume = z.object({
  name: z.string(),
  driver: z.string(),
  mountpoint: z.string(),
});
export type DockerVolume = z.infer<typeof DockerVolume>;

export const DockerVolumeListResult = z.object({
  volumes: z.array(DockerVolume),
});
export type DockerVolumeListResult = z.infer<typeof DockerVolumeListResult>;

export const DockerNetwork = z.object({
  id: z.string(),
  name: z.string(),
  driver: z.string(),
  scope: z.string(),
  /** Le reti predefinite (bridge, host, none) non sono rimovibili. */
  builtin: z.boolean(),
});
export type DockerNetwork = z.infer<typeof DockerNetwork>;

export const DockerNetworkListResult = z.object({
  networks: z.array(DockerNetwork),
});
export type DockerNetworkListResult = z.infer<typeof DockerNetworkListResult>;

/** Statistiche istantanee di un container in esecuzione (docker stats --no-stream). */
export const DockerContainerStats = z.object({
  id: z.string(),
  name: z.string(),
  cpuPercent: z.string(),
  memUsage: z.string(),
  memPercent: z.string(),
});
export type DockerContainerStats = z.infer<typeof DockerContainerStats>;

export const DockerStatsResult = z.object({
  stats: z.array(DockerContainerStats),
});
export type DockerStatsResult = z.infer<typeof DockerStatsResult>;

export const ComposeProject = z.object({
  name: z.string(),
  /** Stato riportato da `docker compose ls` ("running(2)", "exited(1)", …)
   * oppure "inattivo" se il progetto esiste solo su disco. */
  status: z.string(),
});
export type ComposeProject = z.infer<typeof ComposeProject>;

export const ComposeListResult = z.object({
  projects: z.array(ComposeProject),
});
export type ComposeListResult = z.infer<typeof ComposeListResult>;

export const ComposeReadResult = z.object({
  content: z.string(),
});
export type ComposeReadResult = z.infer<typeof ComposeReadResult>;

export const DockerJobKind = z.enum([
  "image.pull",
  "compose.up",
  "compose.down",
  "compose.restart",
  "compose.pull",
]);
export type DockerJobKind = z.infer<typeof DockerJobKind>;

export const DockerJob = z.object({
  id: z.string(),
  kind: DockerJobKind,
  /** Su cosa opera il job: il riferimento immagine o il progetto compose. */
  subject: z.string(),
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type DockerJob = z.infer<typeof DockerJob>;

export const DockerJobStartResult = z.object({
  jobId: z.string(),
});
export type DockerJobStartResult = z.infer<typeof DockerJobStartResult>;
