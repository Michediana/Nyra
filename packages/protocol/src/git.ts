import { z } from "zod";
import { SiteDomain, SitePublicDir } from "./sites.js";

/** Indirizzo di una repository: https://, ssh:// oppure utente@host:percorso.
 * Senza credenziali dentro: quelle hanno i loro campi. */
export const GitUrl = z
  .string()
  .max(1024)
  .regex(
    /^(https?:\/\/[A-Za-z0-9][A-Za-z0-9.-]*(:\d{1,5})?\/[A-Za-z0-9._~%+@\/-]+|ssh:\/\/([A-Za-z0-9_][A-Za-z0-9._-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*(:\d{1,5})?\/[A-Za-z0-9._~%+@\/-]+|[A-Za-z0-9_][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9.-]*:[A-Za-z0-9._~%+@\/-]+)$/,
    "invalid repository URL",
  );
export type GitUrl = z.infer<typeof GitUrl>;

/** Nome di un ramo o di un tag. */
export const GitRef = z
  .string()
  .max(255)
  .regex(/^[^\x00-\x20\x7f~^:?*[\\-][^\x00-\x20\x7f~^:?*[\\]*$/, "invalid branch or tag");
export type GitRef = z.infer<typeof GitRef>;

export const GitCommitId = z.string().regex(/^([0-9a-f]{40}|[0-9a-f]{64})$/, "invalid commit");
export type GitCommitId = z.infer<typeof GitCommitId>;

/** Identificativi creati dall'agent: repository, chiavi, deploy. */
export const GitId = z.string().regex(/^[A-Z0-9]{10,64}$/, "invalid id");
export type GitId = z.infer<typeof GitId>;

/** remote: sta su GitHub, GitLab e simili. push: sta su questo server e la si
 * aggiorna con git push, attraverso l'accesso SSH del sito. */
export const GitSource = z.enum(["remote", "push"]);
export type GitSource = z.infer<typeof GitSource>;

export const GitAuth = z.enum(["none", "token", "key"]);
export type GitAuth = z.infer<typeof GitAuth>;

/** Cosa succede quando arriva un push: auto pubblica, manual scarica soltanto,
 * off non fa niente. */
export const GitMode = z.enum(["auto", "manual", "off"]);
export type GitMode = z.infer<typeof GitMode>;

const GitUsername = z.string().max(255).regex(/^[^\x00-\x1f\x7f]+$/, "invalid username");
const GitToken = z.string().max(4096).regex(/^[^\x00-\x20\x7f]+$/, "invalid token");

/** Comandi eseguiti dopo ogni deploy, con l'utente del sito. */
export const GitScript = z.string().max(65536).regex(/^[^\x00]*$/, "invalid script");

/** Percorsi, anche con *, che da soli non fanno partire un deploy. */
export const GitIgnoredPath = z
  .string()
  .max(255)
  .regex(/^[^\x00-\x1f\x7f:!\/][^\x00-\x1f\x7f]*$/, "invalid path");

const credentials = {
  auth: GitAuth.default("none"),
  /** Solo con token. Se manca il token vale quello già salvato. */
  username: GitUsername.nullable().default(null),
  token: GitToken.nullable().default(null),
  /** Una chiave di site.git.key.create; se manca vale quella già salvata. */
  keyId: GitId.nullable().default(null),
};

export const GitRefsRequest = z.object({
  url: GitUrl,
  ...credentials,
  /** Una repository già collegata, da cui prendere le credenziali che mancano. */
  domain: SiteDomain.nullable().default(null),
  id: GitId.nullable().default(null),
});

export const GitSaveRequest = z.object({
  domain: SiteDomain,
  /** null: ne collega una nuova. */
  id: GitId.nullable().default(null),
  source: GitSource.default("remote"),
  /** Obbligatorio con source "remote". */
  url: GitUrl.nullable().default(null),
  ...credentials,
  branch: GitRef,
  /** Sottocartella del sito in cui vanno i file; vuota per il sito intero. */
  path: SitePublicDir.default(""),
  mode: GitMode.default("auto"),
  script: GitScript.default(""),
  ignoredPaths: z.array(GitIgnoredPath).max(50).default([]),
  /** Pubblica subito dopo aver salvato. */
  deploy: z.boolean().default(false),
});

export const GitWebhookRequest = z.object({
  token: GitId,
  event: z.enum(["push", "ping", "other"]),
  provider: z.string().max(32),
  /** Rami e tag aggiornati, in forma intera; vuoto se non si capisce. */
  refs: z.array(z.string().max(512)).max(100),
});

export const GitCommit = z.object({
  id: GitCommitId,
  author: z.string(),
  date: z.string(),
  message: z.string(),
});
export type GitCommit = z.infer<typeof GitCommit>;

/** skipped: non c'era niente da pubblicare. */
export const GitDeploymentState = z.enum(["queued", "running", "success", "error", "skipped"]);
export type GitDeploymentState = z.infer<typeof GitDeploymentState>;

export const GitDeployment = z.object({
  id: GitId,
  /** fetch: scarica le novità senza pubblicarle. */
  kind: z.enum(["deploy", "fetch"]),
  trigger: z.enum(["user", "webhook", "push"]),
  username: z.string(),
  state: GitDeploymentState,
  commit: z.string(),
  message: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type GitDeployment = z.infer<typeof GitDeployment>;

/** Risultato di site.git.deployment. */
export const GitDeploymentLog = GitDeployment.extend({ log: z.string() });
export type GitDeploymentLog = z.infer<typeof GitDeploymentLog>;

export const GitDelivery = z.object({
  at: z.string(),
  provider: z.string(),
  refs: z.array(z.string()),
  outcome: z.string(),
});
export type GitDelivery = z.infer<typeof GitDelivery>;

export const GitRepository = z.object({
  id: GitId,
  source: GitSource,
  url: z.string(),
  auth: GitAuth,
  username: z.string(),
  publicKey: z.string(),
  branch: GitRef,
  path: SitePublicDir,
  mode: GitMode,
  /** null se chi chiede non è admin: può contenere password. */
  script: z.string().nullable(),
  ignoredPaths: z.array(z.string()),
  /** null se chi chiede non è admin: chi lo conosce può far partire un deploy. */
  webhookToken: z.string().nullable(),
  /** Con source "push", la cartella a cui fare git push. */
  pushPath: z.string().nullable(),
  /** Gli ultimi scaricati, dal più recente. */
  commits: z.array(GitCommit),
  fetchedAt: z.string().nullable(),
  deployedCommit: z.string(),
  deployments: z.array(GitDeployment),
  webhooks: z.array(GitDelivery),
  createdAt: z.string(),
});
export type GitRepository = z.infer<typeof GitRepository>;

export const SiteGitResult = z.object({
  supported: z.boolean(),
  message: z.string().nullable(),
  /** Manca solo git: lo installa site.git.install. */
  installable: z.boolean(),
  repositories: z.array(GitRepository),
});
export type SiteGitResult = z.infer<typeof SiteGitResult>;

export const GitRefsResult = z.object({
  defaultBranch: z.string().nullable(),
  branches: z.array(z.string()),
  tags: z.array(z.string()),
});
export type GitRefsResult = z.infer<typeof GitRefsResult>;

export const GitKeyResult = z.object({ keyId: GitId, publicKey: z.string() });
export type GitKeyResult = z.infer<typeof GitKeyResult>;
