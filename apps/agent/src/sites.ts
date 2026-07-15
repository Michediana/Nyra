import {
  existsSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import type {
  Site,
  SiteCreateOperation,
  SiteDeleteOperation,
  SiteJob,
  SiteJobOperation,
  SiteJobStartResult,
  SiteListOperation,
  SiteListResult,
  SiteMutateResult,
  SiteSettings,
  SiteSsl,
  SiteSslIssueOperation,
  SiteToggleOperation,
  SiteUpdateOperation,
} from "@nyra/protocol";
import type { AdapterOutcome } from "./adapters/agent-adapter.js";
import { query } from "./pkg/exec.js";
import { siteJobs, startSiteJob, type JobStep } from "./jobs.js";

/** I siti gestiti dal pannello vivono qui: una directory per dominio con
 * site.json (metadati), nginx.conf (vhost generato) e logs/. Il dominio è già
 * validato dallo schema (niente separatori), quindi è usabile come path. */
const SITES_ROOT =
  process.env.NYRA_SITES_ROOT ??
  (process.platform === "linux"
    ? "/var/lib/nyra/sites"
    : join(homedir(), ".nyra", "sites"));

/** Radice delle document root: WWW_ROOT/<dominio>. */
const WWW_ROOT =
  process.env.NYRA_WWW_ROOT ??
  (process.platform === "linux" ? "/var/www" : join(homedir(), ".nyra", "www"));

/** Config dir di certbot: il default upstream su Linux, una dir per-utente
 * altrove (il certbot Homebrew non può scrivere /etc/letsencrypt senza sudo). */
const LETSENCRYPT_DIR =
  process.env.NYRA_LETSENCRYPT_DIR ??
  (process.platform === "linux"
    ? "/etc/letsencrypt"
    : join(homedir(), ".nyra", "letsencrypt"));

const SITE_FILE = "site.json";
const CONF_FILE = "nginx.conf";

/** Metadati persistiti in site.json: le impostazioni più i campi decisi
 * dall'agent alla creazione. */
type SiteRecord = SiteSettings & { root: string; createdAt: string };

function siteDir(domain: string): string {
  return join(SITES_ROOT, domain);
}

function confPath(domain: string): string {
  return join(siteDir(domain), CONF_FILE);
}

/** Il binario nginx non è detto sia nel PATH dell'agent (brew su macOS,
 * /usr/sbin su Debian): si cerca nei percorsi canonici. */
function findNginxBinary(): string | null {
  const candidates = process.env.NYRA_NGINX_BIN
    ? [process.env.NYRA_NGINX_BIN]
    : [
        "/opt/homebrew/bin/nginx",
        "/usr/local/bin/nginx",
        "/usr/sbin/nginx",
        "/usr/bin/nginx",
      ];
  return candidates.find((candidate) => existsSync(candidate)) ?? null;
}

function findCertbotBinary(): string | null {
  const candidates = process.env.NYRA_CERTBOT_BIN
    ? [process.env.NYRA_CERTBOT_BIN]
    : [
        "/opt/homebrew/bin/certbot",
        "/usr/local/bin/certbot",
        "/usr/bin/certbot",
        "/snap/bin/certbot",
      ];
  return candidates.find((candidate) => existsSync(candidate)) ?? null;
}

/** Directory dei vhost attivi, già inclusa dalla configurazione di default di
 * nginx: sites-enabled su Debian/Ubuntu, servers/ nel prefix Homebrew.
 * Un sito è "abilitato" quando il suo nginx.conf è linkato qui dentro. */
function findEnabledDir(): string | null {
  const candidates = process.env.NYRA_NGINX_SITES_DIR
    ? [process.env.NYRA_NGINX_SITES_DIR]
    : process.platform === "linux"
      ? ["/etc/nginx/sites-enabled"]
      : ["/opt/homebrew/etc/nginx/servers", "/usr/local/etc/nginx/servers"];
  return candidates.find((candidate) => existsSync(candidate)) ?? null;
}

function enabledLinkPath(enabledDir: string, domain: string): string {
  return join(enabledDir, `nyra-${domain}.conf`);
}

const NGINX_MISSING_ERROR =
  "directory dei vhost nginx non trovata: installa nginx dall'App Store";

/** Upstream PHP-FPM per versione. Sui pacchetti Debian/Ubuntu ogni versione ha
 * il proprio socket; con Homebrew php-fpm ascolta su 127.0.0.1:9000 qualunque
 * sia la versione (in sviluppo se ne tiene attiva una alla volta). */
function phpUpstream(version: string): string {
  return process.platform === "linux"
    ? `unix:/run/php/php${version}-fpm.sock`
    : "127.0.0.1:9000";
}

/** true quando il certificato configurato esiste davvero sul disco: solo in
 * quel caso il vhost espone la porta 443 (altrimenti nginx -t fallirebbe). */
function certificateReady(ssl: SiteSsl): boolean {
  return (
    ssl.mode !== "none" &&
    ssl.certPath !== null &&
    ssl.keyPath !== null &&
    existsSync(ssl.certPath) &&
    existsSync(ssl.keyPath)
  );
}

/** Location del backend (root/index/proxy), condivise dai blocchi 80 e 443. */
function backendLines(site: SiteRecord): string[] {
  if (site.kind === "proxy") {
    return [
      "    location / {",
      `        proxy_pass http://127.0.0.1:${site.proxyPort};`,
      "        proxy_set_header Host $host;",
      "        proxy_set_header X-Real-IP $remote_addr;",
      "        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;",
      "        proxy_set_header X-Forwarded-Proto $scheme;",
      "    }",
    ];
  }
  const lines = [`    root ${site.root};`];
  if (site.kind === "php") {
    lines.push(
      "    index index.php index.html;",
      "    location / {",
      "        try_files $uri $uri/ /index.php?$query_string;",
      "    }",
      "    location ~ \\.php$ {",
      // fastcgi_params è relativo al prefix di nginx: esiste sia su
      // Debian/Ubuntu che nell'installazione Homebrew
      "        include fastcgi_params;",
      `        fastcgi_pass ${phpUpstream(site.phpVersion!)};`,
      "        fastcgi_index index.php;",
      "        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;",
      "    }",
    );
  } else {
    lines.push(
      "    index index.html index.htm;",
      "    location / {",
      "        try_files $uri $uri/ =404;",
      "    }",
    );
  }
  return lines;
}

function renderNginxConf(site: SiteRecord): string {
  const serverNames = [site.domain, ...site.aliases].join(" ");
  const logs = join(siteDir(site.domain), "logs");
  const logLines = [
    `    access_log ${join(logs, "access.log")};`,
    `    error_log ${join(logs, "error.log")};`,
  ];
  // la challenge ACME (webroot) deve restare servita su HTTP anche con il
  // redirect attivo e anche per i siti proxy: certbot ci scrive dentro
  const acmeLines = [
    "    location ^~ /.well-known/acme-challenge/ {",
    `        root ${site.root};`,
    "    }",
  ];
  const https = certificateReady(site.ssl);

  const lines = [
    `# Generato da Nyra per ${site.domain}: non modificare a mano, viene`,
    "# sovrascritto a ogni salvataggio dal pannello.",
    "server {",
    "    listen 80;",
    `    server_name ${serverNames};`,
    ...logLines,
    ...acmeLines,
  ];
  if (https && site.ssl.redirectHttp) {
    lines.push(
      "    location / {",
      "        return 301 https://$host$request_uri;",
      "    }",
    );
  } else {
    lines.push(...backendLines(site));
  }
  lines.push("}");

  if (https) {
    lines.push(
      "",
      "server {",
      "    listen 443 ssl;",
      `    server_name ${serverNames};`,
      `    ssl_certificate ${site.ssl.certPath};`,
      `    ssl_certificate_key ${site.ssl.keyPath};`,
      ...logLines,
      ...backendLines(site),
      "}",
    );
  }

  lines.push("");
  return lines.join("\n");
}

function placeholderIndexHtml(domain: string): string {
  return [
    "<!doctype html>",
    '<html lang="it">',
    `<head><meta charset="utf-8"><title>${domain}</title></head>`,
    `<body style="font-family: system-ui; margin: 4rem auto; max-width: 40rem">`,
    `<h1>${domain}</h1>`,
    "<p>Il sito è attivo. Questa pagina è stata creata da Nyra: sostituiscila",
    "caricando i tuoi file nella document root.</p>",
    "</body>",
    "</html>",
    "",
  ].join("\n");
}

function readSiteRecord(domain: string): SiteRecord | null {
  try {
    const parsed = JSON.parse(
      readFileSync(join(siteDir(domain), SITE_FILE), "utf8"),
    ) as SiteRecord;
    if (!parsed || typeof parsed !== "object" || parsed.domain !== domain) {
      return null;
    }
    // il file lo scrive solo l'agent; i default coprono i record scritti
    // prima dell'introduzione di proxyTarget/ssl
    return {
      ...parsed,
      proxyTarget: parsed.proxyTarget ?? "custom",
      ssl: parsed.ssl ?? {
        mode: "none",
        certPath: null,
        keyPath: null,
        redirectHttp: true,
        letsencryptEmail: null,
      },
    };
  } catch {
    return null;
  }
}

function writeSiteFiles(record: SiteRecord): void {
  mkdirSync(join(siteDir(record.domain), "logs"), { recursive: true });
  writeFileSync(join(siteDir(record.domain), SITE_FILE), JSON.stringify(record, null, 2));
  writeFileSync(confPath(record.domain), renderNginxConf(record));
}

/** Con SSL manuale i file indicati devono esistere: un percorso sbagliato
 * lascerebbe il sito su HTTP senza che l'utente se ne accorga. */
function validateManualSsl(settings: SiteSettings): string | null {
  if (settings.ssl.mode !== "manual") return null;
  for (const path of [settings.ssl.certPath!, settings.ssl.keyPath!]) {
    if (!existsSync(path)) {
      return `file del certificato non trovato: ${path}`;
    }
  }
  return null;
}

/** Valida l'intera configurazione (nginx -t) e ricarica. Il test fallito è un
 * errore hard (chi chiama fa rollback); il reload fallito è solo un warning,
 * tipicamente nginx non è in esecuzione e applicherà la config all'avvio. */
async function nginxTestAndReload(): Promise<
  { ok: true; warning: string | null } | { ok: false; error: string }
> {
  const nginx = findNginxBinary();
  if (!nginx) {
    return {
      ok: true,
      warning:
        "binario nginx non trovato: configurazione scritta ma non ricaricata",
    };
  }
  const test = await query(nginx, ["-t"]);
  if (test.code !== 0) {
    return {
      ok: false,
      error: `la configurazione non supera nginx -t:\n${test.stderr.trim()}`,
    };
  }
  const reload = await query(nginx, ["-s", "reload"]);
  if (reload.code !== 0) {
    return {
      ok: true,
      warning: `configurazione valida ma reload non riuscito (nginx è in esecuzione?): ${reload.stderr.trim()}`,
    };
  }
  return { ok: true, warning: null };
}

function toSite(record: SiteRecord, enabledDir: string | null): Site {
  return {
    domain: record.domain,
    aliases: record.aliases,
    kind: record.kind,
    phpVersion: record.phpVersion,
    proxyPort: record.proxyPort,
    proxyTarget: record.proxyTarget,
    ssl: record.ssl,
    certificateReady: certificateReady(record.ssl),
    root: record.root,
    enabled:
      enabledDir !== null && existsSync(enabledLinkPath(enabledDir, record.domain)),
    createdAt: record.createdAt,
  };
}

export const siteAdapterMethods = {
  async siteList(_operation: SiteListOperation): Promise<AdapterOutcome<SiteListResult>> {
    mkdirSync(SITES_ROOT, { recursive: true });
    const enabledDir = findEnabledDir();
    const sites = readdirSync(SITES_ROOT, { withFileTypes: true })
      .filter((entry) => entry.isDirectory())
      .map((entry) => readSiteRecord(entry.name))
      .filter((record): record is SiteRecord => record !== null)
      .sort((a, b) => a.domain.localeCompare(b.domain))
      .map((record) => toSite(record, enabledDir));
    return {
      ok: true,
      result: {
        supported: enabledDir !== null,
        message: enabledDir === null ? NGINX_MISSING_ERROR : null,
        sites,
      },
    };
  },

  async siteCreate(
    operation: SiteCreateOperation,
  ): Promise<AdapterOutcome<SiteMutateResult>> {
    const settings = operation.payload;
    const enabledDir = findEnabledDir();
    if (!enabledDir) {
      return { ok: false, error: NGINX_MISSING_ERROR };
    }
    if (existsSync(join(siteDir(settings.domain), SITE_FILE))) {
      return { ok: false, error: "esiste già un sito con questo dominio" };
    }
    const sslError = validateManualSsl(settings);
    if (sslError) {
      return { ok: false, error: sslError };
    }

    const root = join(WWW_ROOT, settings.domain);
    const record: SiteRecord = {
      ...settings,
      root,
      createdAt: new Date().toISOString(),
    };
    mkdirSync(root, { recursive: true });
    // pagina segnaposto solo se la root è vuota: mai toccare file esistenti
    if (readdirSync(root).length === 0) {
      writeFileSync(join(root, "index.html"), placeholderIndexHtml(settings.domain));
    }
    writeSiteFiles(record);

    const link = enabledLinkPath(enabledDir, settings.domain);
    rmSync(link, { force: true });
    symlinkSync(confPath(settings.domain), link);

    const outcome = await nginxTestAndReload();
    if (!outcome.ok) {
      // rollback completo: il vhost rotto non deve restare attivo né in lista
      // (la document root resta, potrebbe contenere file dell'utente)
      rmSync(link, { force: true });
      rmSync(siteDir(settings.domain), { recursive: true, force: true });
      return { ok: false, error: outcome.error };
    }
    return { ok: true, result: { warning: outcome.warning } };
  },

  async siteUpdate(
    operation: SiteUpdateOperation,
  ): Promise<AdapterOutcome<SiteMutateResult>> {
    const settings = operation.payload;
    const previous = readSiteRecord(settings.domain);
    if (!previous) {
      return { ok: false, error: "sito non trovato" };
    }
    const sslError = validateManualSsl(settings);
    if (sslError) {
      return { ok: false, error: sslError };
    }
    // i percorsi Let's Encrypt li gestisce l'agent (site.ssl.issue): un update
    // che passa da/resta su letsencrypt non deve poterli sovrascrivere
    const ssl: SiteSsl =
      settings.ssl.mode === "letsencrypt"
        ? {
            ...settings.ssl,
            certPath: previous.ssl.mode === "letsencrypt" ? previous.ssl.certPath : null,
            keyPath: previous.ssl.mode === "letsencrypt" ? previous.ssl.keyPath : null,
          }
        : settings.ssl;
    const record: SiteRecord = {
      ...settings,
      ssl,
      root: previous.root,
      createdAt: previous.createdAt,
    };
    writeSiteFiles(record);

    const enabledDir = findEnabledDir();
    const enabled =
      enabledDir !== null && existsSync(enabledLinkPath(enabledDir, settings.domain));
    if (!enabled) {
      // vhost non attivo: nessun reload, la config verrà validata all'abilitazione
      return { ok: true, result: { warning: null } };
    }

    const outcome = await nginxTestAndReload();
    if (!outcome.ok) {
      // si ripristina la configurazione precedente, che era valida
      writeSiteFiles(previous);
      await nginxTestAndReload();
      return { ok: false, error: outcome.error };
    }
    return { ok: true, result: { warning: outcome.warning } };
  },

  async siteToggle(
    operation: SiteToggleOperation,
  ): Promise<AdapterOutcome<SiteMutateResult>> {
    const { domain, enabled } = operation.payload;
    if (!readSiteRecord(domain)) {
      return { ok: false, error: "sito non trovato" };
    }
    const enabledDir = findEnabledDir();
    if (!enabledDir) {
      return { ok: false, error: NGINX_MISSING_ERROR };
    }
    const link = enabledLinkPath(enabledDir, domain);
    rmSync(link, { force: true });
    if (enabled) {
      symlinkSync(confPath(domain), link);
    }
    const outcome = await nginxTestAndReload();
    if (!outcome.ok) {
      rmSync(link, { force: true });
      return { ok: false, error: outcome.error };
    }
    return { ok: true, result: { warning: outcome.warning } };
  },

  async siteDelete(
    operation: SiteDeleteOperation,
  ): Promise<AdapterOutcome<SiteMutateResult>> {
    const { domain } = operation.payload;
    if (!readSiteRecord(domain)) {
      return { ok: false, error: "sito non trovato" };
    }
    const enabledDir = findEnabledDir();
    if (enabledDir) {
      rmSync(enabledLinkPath(enabledDir, domain), { force: true });
    }
    rmSync(siteDir(domain), { recursive: true, force: true });
    // la document root non si tocca: può contenere file dell'utente
    const outcome = await nginxTestAndReload();
    return {
      ok: true,
      result: { warning: outcome.ok ? outcome.warning : outcome.error },
    };
  },

  async siteSslIssue(
    operation: SiteSslIssueOperation,
  ): Promise<AdapterOutcome<SiteJobStartResult>> {
    const { domain, email } = operation.payload;
    const record = readSiteRecord(domain);
    if (!record) {
      return { ok: false, error: "sito non trovato" };
    }
    const enabledDir = findEnabledDir();
    if (!enabledDir || !existsSync(enabledLinkPath(enabledDir, domain))) {
      return {
        ok: false,
        error:
          "il sito deve essere abilitato: certbot valida il dominio via HTTP sulla porta 80",
      };
    }
    const certbot = findCertbotBinary();
    if (!certbot) {
      return {
        ok: false,
        error:
          "certbot non trovato: installalo (apt install certbot / brew install certbot)",
      };
    }

    const effectiveEmail = email ?? record.ssl.letsencryptEmail;
    const args = [
      "certonly",
      "--webroot",
      "--webroot-path",
      record.root,
      "--cert-name",
      domain,
      "-d",
      domain,
      ...record.aliases.flatMap((alias) => ["-d", alias]),
      "--non-interactive",
      "--agree-tos",
      ...(effectiveEmail
        ? ["--email", effectiveEmail]
        : ["--register-unsafely-without-email"]),
      "--config-dir",
      LETSENCRYPT_DIR,
      "--work-dir",
      join(LETSENCRYPT_DIR, "work"),
      "--logs-dir",
      join(LETSENCRYPT_DIR, "logs"),
    ];

    const steps: JobStep[] = [
      { label: `certbot certonly (${domain})`, binary: certbot, args },
      {
        label: "attivazione del certificato sul vhost",
        fn: async (append) => {
          const current = readSiteRecord(domain);
          if (!current) {
            throw new Error("sito non trovato dopo l'emissione");
          }
          current.ssl = {
            ...current.ssl,
            mode: "letsencrypt",
            certPath: join(LETSENCRYPT_DIR, "live", domain, "fullchain.pem"),
            keyPath: join(LETSENCRYPT_DIR, "live", domain, "privkey.pem"),
            letsencryptEmail: effectiveEmail,
          };
          writeSiteFiles(current);
          append("vhost rigenerato con listen 443 e redirect secondo impostazioni");
          const outcome = await nginxTestAndReload();
          if (!outcome.ok) {
            throw new Error(outcome.error);
          }
          if (outcome.warning) {
            append(outcome.warning);
          }
          append("nginx ricaricato: il sito è servito in HTTPS");
        },
      },
    ];

    const started = startSiteJob("ssl.issue", domain, steps);
    return started.ok
      ? { ok: true, result: { jobId: started.jobId } }
      : { ok: false, error: started.error };
  },

  async siteJob(operation: SiteJobOperation): Promise<AdapterOutcome<SiteJob>> {
    const job = siteJobs.get(operation.payload.jobId);
    if (!job) {
      return { ok: false, error: "job non trovato (potrebbe essere scaduto)" };
    }
    return { ok: true, result: job };
  },
};
