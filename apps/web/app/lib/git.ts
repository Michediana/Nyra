import { apiFetch } from "~/lib/api";
import type { SiteKind } from "~/lib/sites";

// Tipi speculari a @nyra/protocol (git.ts).
export type GitSource = "remote" | "push";
export type GitAuth = "none" | "token" | "key";
export type GitMode = "auto" | "manual" | "off";
export type GitCommit = { id: string; author: string; date: string; message: string };
export type GitDeploymentState = "queued" | "running" | "success" | "error" | "skipped";

export type GitDeployment = {
  id: string;
  kind: "deploy" | "fetch";
  trigger: "user" | "webhook" | "push";
  username: string;
  state: GitDeploymentState;
  commit: string;
  message: string;
  startedAt: string;
  finishedAt: string | null;
  error: string | null;
};

export type GitRepository = {
  id: string;
  source: GitSource;
  url: string;
  auth: GitAuth;
  username: string;
  publicKey: string;
  branch: string;
  path: string;
  mode: GitMode;
  /** null se non si è admin */
  script: string | null;
  ignoredPaths: string[];
  webhookToken: string | null;
  /** solo con source "push" */
  pushPath: string | null;
  commits: GitCommit[];
  fetchedAt: string | null;
  deployedCommit: string;
  deployments: GitDeployment[];
  webhooks: Array<{ at: string; provider: string; refs: string[]; outcome: string }>;
  createdAt: string;
};

export type SiteGit = {
  supported: boolean;
  message: string | null;
  /** manca solo git, che si installa dal pannello */
  installable: boolean;
  repositories: GitRepository[];
};

export type GitRefs = { defaultBranch: string | null; branches: string[]; tags: string[] };

type Answer<T> = { data: T; error: null } | { data: null; error: string };

async function answer<T>(request: Promise<Response>): Promise<Answer<T>> {
  try {
    const response = await request;
    const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
    if (response.ok && body) return { data: body, error: null };
    return { data: null, error: body?.error ?? `operazione fallita (HTTP ${response.status})` };
  } catch {
    return { data: null, error: "server non raggiungibile" };
  }
}

/** Senza dominio dice solo se Git si può usare su questo server. */
export const loadGit = (domain?: string) =>
  answer<SiteGit>(
    apiFetch(`/api/sites/git${domain ? `?domain=${encodeURIComponent(domain)}` : ""}`),
  );

export const postGit = <T = object>(action: string, payload: object = {}) =>
  answer<T>(
    apiFetch(`/api/sites/git/${action}`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(payload),
    }),
  );

/** Una repository mentre la si collega o la si modifica. */
export type GitDraft = {
  source: GitSource;
  url: string;
  auth: GitAuth;
  username: string;
  token: string;
  keyId: string | null;
  publicKey: string;
  branch: string;
  path: string;
  mode: GitMode;
  script: string;
  ignoredPaths: string;
  /** letti dalla repository: provano che l'accesso funziona */
  refs: GitRefs | null;
};

export const newDraft = (repo?: GitRepository): GitDraft => ({
  source: repo?.source ?? "remote",
  url: repo?.url ?? "",
  auth: repo?.auth ?? "none",
  username: repo?.username ?? "",
  token: "",
  keyId: null,
  publicKey: repo?.publicKey ?? "",
  branch: repo?.branch ?? "",
  path: repo?.path ?? "",
  mode: repo?.mode ?? "auto",
  script: repo?.script ?? "",
  ignoredPaths: repo?.ignoredPaths.join("\n") ?? "",
  refs: null,
});

const URL_FORMAT =
  /^(https?:\/\/[A-Za-z0-9][A-Za-z0-9.-]*(:\d{1,5})?\/[A-Za-z0-9._~%+@/-]+|ssh:\/\/([A-Za-z0-9_][A-Za-z0-9._-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*(:\d{1,5})?\/[A-Za-z0-9._~%+@/-]+|[A-Za-z0-9_][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9.-]*:[A-Za-z0-9._~%+@/-]+)$/;
const REF_FORMAT = /^[^\x00-\x20\x7f~^:?*[\\-][^\x00-\x20\x7f~^:?*[\\]*$/;

export const gitUrlValid = (url: string) => URL_FORMAT.test(url.trim());
export const isWebUrl = (url: string) => /^https?:\/\//.test(url.trim());

/** Host e percorso ("utente/progetto") di un indirizzo, per le forme comuni. */
export function gitProject(url: string): { host: string; path: string } | null {
  const text = url.trim();
  const match =
    /^https?:\/\/([^/]+)\/(.+)$/.exec(text) ??
    /^ssh:\/\/(?:[^@/]+@)?([^/:]+)(?::\d+)?\/(.+)$/.exec(text) ??
    /^[^@/]+@([^:]+):(.+)$/.exec(text);
  if (!match?.[1] || !match[2]) return null;
  return { host: match[1], path: match[2].replace(/\/+$/, "").replace(/\.git$/, "") };
}

/** La deploy key vuole l'indirizzo SSH, il resto quello HTTPS: chi cambia
 * accesso non deve tornare su GitHub a copiare l'altro. */
export function urlFor(auth: GitAuth, url: string): string {
  const project = gitProject(url);
  if (!project || !gitUrlValid(url)) return url;
  if (auth === "key" && isWebUrl(url) && !project.host.includes(":")) {
    return `git@${project.host}:${project.path}.git`;
  }
  if (auth !== "key" && !isWebUrl(url)) return `https://${project.host}/${project.path}.git`;
  return url;
}

/** Le pagine in cui aggiungere la deploy key e il webhook, dove si conoscono. */
export function providerPages(url: string): { name: string; keys: string; webhooks: string } | null {
  const project = gitProject(url);
  if (!project) return null;
  const base = `https://${project.host}/${project.path}`;
  switch (project.host) {
    case "github.com":
      return { name: "GitHub", keys: `${base}/settings/keys/new`, webhooks: `${base}/settings/hooks/new` };
    case "gitlab.com":
      return { name: "GitLab", keys: `${base}/-/settings/repository`, webhooks: `${base}/-/hooks` };
    case "bitbucket.org":
      return {
        name: "Bitbucket",
        keys: `${base}/admin/access-keys/`,
        webhooks: `${base}/admin/webhooks`,
      };
  }
  return null;
}

const cleanPath = (text: string) => text.trim().replace(/^(\.?\/)+/, "").replace(/\/+$/, "");
const lines = (text: string) =>
  text
    .split("\n")
    .map((line) => line.trim().replace(/^(\.?\/)+/, ""))
    .filter((line) => line !== "");

/** Cosa manca per poter leggere i rami; null se si può provare. */
export function accessProblem(draft: GitDraft, saved?: GitRepository): string | null {
  if (draft.url.trim() === "") return "";
  if (!gitUrlValid(draft.url)) {
    return "L'indirizzo non è valido: copialo dal pulsante Clone o Code della repository, senza password.";
  }
  if (draft.auth === "token" && draft.token.trim() === "" && saved?.auth !== "token") return "";
  if (draft.auth === "key" && !draft.keyId && saved?.auth !== "key") return "";
  return null;
}

export function draftProblem(draft: GitDraft, saved?: GitRepository): string | null {
  if (draft.source === "remote") {
    const problem = accessProblem(draft, saved);
    if (problem !== null) return problem;
  }
  if (!REF_FORMAT.test(draft.branch.trim())) return "";
  const path = cleanPath(draft.path);
  if (path !== "" && !/^[A-Za-z0-9_-][A-Za-z0-9_.-]*(\/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*$/.test(path)) {
    return "La cartella di destinazione non è valida: solo lettere senza accenti, cifre, punti, - e _.";
  }
  if (lines(draft.ignoredPaths).some((line) => /^[:!]/.test(line) || line.length > 255)) {
    return "Un percorso da ignorare non può iniziare con : o con !";
  }
  return null;
}

const accessFields = (draft: GitDraft) => ({
  url: draft.url.trim(),
  auth: draft.auth,
  username: draft.auth === "token" ? draft.username.trim() || null : null,
  token: draft.auth === "token" ? draft.token.trim() || null : null,
  keyId: draft.auth === "key" ? draft.keyId : null,
});

/** Il corpo di /api/sites/git/refs. */
export const refsPayload = (draft: GitDraft, saved?: { domain: string; id: string }) => ({
  ...accessFields(draft),
  ...saved,
});

/** Il corpo di /api/sites/git/save. */
export const savePayload = (domain: string, draft: GitDraft, deploy: boolean, id?: string) => ({
  domain,
  ...(id ? { id } : {}),
  source: draft.source,
  ...(draft.source === "remote" ? accessFields(draft) : {}),
  branch: draft.branch.trim(),
  path: cleanPath(draft.path),
  mode: draft.mode,
  script: draft.script,
  ignoredPaths: lines(draft.ignoredPaths),
  deploy,
});

export const webhookUrl = (token: string) => `${window.location.origin}/api/git/webhook/${token}`;

/** Un pannello che da internet non si raggiunge non riceve webhook. */
export function webhookReachable(): boolean {
  const host = window.location.hostname;
  return !/^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|\[)/.test(host);
}

/** Script di partenza per i casi più comuni. */
export const SCRIPT_EXAMPLES: Partial<Record<SiteKind, Array<{ label: string; script: string }>>> = {
  php: [
    {
      label: "Composer",
      script: `# Scarica Composer la prima volta
command -v composer >/dev/null || {
  mkdir -p ~/bin
  curl -fsSL https://getcomposer.org/download/latest-stable/composer.phar -o ~/bin/composer
  chmod +x ~/bin/composer
}
composer install --no-dev --optimize-autoloader --no-interaction
`,
    },
    {
      label: "Laravel",
      script: `# Scarica Composer la prima volta
command -v composer >/dev/null || {
  mkdir -p ~/bin
  curl -fsSL https://getcomposer.org/download/latest-stable/composer.phar -o ~/bin/composer
  chmod +x ~/bin/composer
}
composer install --no-dev --optimize-autoloader --no-interaction
php artisan migrate --force
php artisan optimize
# npm ci && npm run build
`,
    },
  ],
  static: [{ label: "Build con npm", script: "npm ci\nnpm run build\n" }],
  node: [
    {
      label: "npm",
      script: "npm ci\nnpm run build --if-present\nnpm prune --omit=dev\n",
    },
  ],
};

export const STATE_LABELS: Record<GitDeploymentState, string> = {
  queued: "in coda",
  running: "in corso",
  success: "riuscito",
  error: "errore",
  skipped: "saltato",
};

export const isActive = (deployment: GitDeployment) =>
  deployment.state === "queued" || deployment.state === "running";
