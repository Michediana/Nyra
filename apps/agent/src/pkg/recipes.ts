import { readFileSync, writeFileSync } from "node:fs";
import type { AppId } from "@nyra/protocol";
import type { JobStep } from "../jobs.js";

export type OsRelease = {
  /** ID di /etc/os-release: "debian", "ubuntu", … */
  id: string;
  /** VERSION_CODENAME: "bookworm", "noble", … */
  codename: string;
};

export function readOsRelease(): OsRelease {
  let content = "";
  try {
    content = readFileSync("/etc/os-release", "utf8");
  } catch {
    return { id: "unknown", codename: "" };
  }
  const field = (key: string): string => {
    const match = content.match(new RegExp(`^${key}=("?)(.*)\\1$`, "m"));
    return match?.[2] ?? "";
  };
  return { id: field("ID"), codename: field("VERSION_CODENAME") };
}

/** Recipe apt di un'app del catalogo: quali pacchetti installare/rimuovere,
 * quale pacchetto interrogare per lo stato e come predisporre eventuali
 * repository aggiuntivi prima dell'installazione. */
export type AptRecipe = {
  packages: string[];
  statusPackage: string;
  /** Quando più voci di catalogo condividono lo stesso pacchetto (es.
   * mariadb-server per 10.11 e 11.4), la versione installata — epoch escluso —
   * deve iniziare con questo prefisso per contare come "questa" voce. */
  versionPrefix?: string;
  /** Glob apt (pkg=glob) applicato all'install: vincola la serie richiesta
   * anche quando altri repository offrono lo stesso pacchetto in versione
   * diversa (es. il mysql-server 8.0 dell'archivio Ubuntu al posto dell'8.4
   * di repo.mysql.com, che su arm64 non esiste). A differenza di
   * versionPrefix include l'eventuale epoch. */
  installVersionGlob?: string;
  repoSteps: (os: OsRelease) => JobStep[];
};

function command(label: string, binary: string, args: string[]): JobStep {
  return { label, binary, args };
}

function aptInstall(packages: string[]): JobStep {
  return command(
    `apt-get install ${packages.join(" ")}`,
    "apt-get",
    ["install", "-y", ...packages],
  );
}

const SURY_KEYRING_DEB = "/tmp/nyra-sury-keyring.deb";
const SURY_SOURCES_LIST = "/etc/apt/sources.list.d/nyra-php-sury.list";
const LITESPEED_REPO_SCRIPT = "/tmp/nyra-litespeed-repo.sh";
const MONGODB_ASC = "/tmp/nyra-mongodb-server.asc";
const MONGODB_SOURCES_LIST = "/etc/apt/sources.list.d/nyra-mongodb-org.list";
const MARIADB_ASC = "/tmp/nyra-mariadb-release.asc";
const MARIADB_KEYRING = "/usr/share/keyrings/nyra-mariadb.gpg";
const MARIADB_SOURCES_LIST = "/etc/apt/sources.list.d/nyra-mariadb.list";
const MYSQL_ASC = "/tmp/nyra-mysql-release.asc";
const MYSQL_KEYRING = "/usr/share/keyrings/nyra-mysql.gpg";
const MYSQL_SOURCES_LIST = "/etc/apt/sources.list.d/nyra-mysql.list";

/** Le versioni PHP multiple arrivano dal PPA di Ondřej Surý su Ubuntu e dal
 * repository packages.sury.org su Debian (lo stesso maintainer). */
function phpRepoSteps(os: OsRelease): JobStep[] {
  if (os.id === "ubuntu") {
    return [
      aptInstall(["software-properties-common"]),
      command("aggiungo il PPA ondrej/php", "add-apt-repository", ["-y", "ppa:ondrej/php"]),
    ];
  }
  return [
    aptInstall(["curl", "ca-certificates"]),
    command("scarico il keyring di packages.sury.org", "curl", [
      "-fsSLo",
      SURY_KEYRING_DEB,
      "https://packages.sury.org/debsuryorg-archive-keyring.deb",
    ]),
    command("installo il keyring", "dpkg", ["-i", SURY_KEYRING_DEB]),
    {
      label: `configuro ${SURY_SOURCES_LIST}`,
      fn: async (append) => {
        const codename = os.codename || "bookworm";
        writeFileSync(
          SURY_SOURCES_LIST,
          `deb [signed-by=/usr/share/keyrings/debsuryorg-archive-keyring.gpg] https://packages.sury.org/php/ ${codename} main\n`,
        );
        append(`repository sury configurato per "${codename}"`);
      },
    },
  ];
}

/** OpenLiteSpeed non è nei repository Debian/Ubuntu: si usa lo script
 * ufficiale repo.litespeed.sh, scaricato su file ed eseguito senza pipe. */
function litespeedRepoSteps(): JobStep[] {
  return [
    aptInstall(["curl", "ca-certificates"]),
    command("scarico lo script del repository LiteSpeed", "curl", [
      "-fsSLo",
      LITESPEED_REPO_SCRIPT,
      "https://repo.litespeed.sh",
    ]),
    command("registro il repository LiteSpeed", "bash", [LITESPEED_REPO_SCRIPT]),
  ];
}

/** MongoDB non è nei repository Debian/Ubuntu: si usa repo.mongodb.org,
 * che pubblica un canale per ogni serie (7.0, 8.0) oltre che per
 * distribuzione e codename. Il sources list è unico per famiglia: scegliere
 * un'altra versione lo sovrascrive. */
function mongodbRepoSteps(version: string, os: OsRelease): JobStep[] {
  const distro = os.id === "ubuntu" ? "ubuntu" : "debian";
  const component = os.id === "ubuntu" ? "multiverse" : "main";
  const codename = os.codename || (os.id === "ubuntu" ? "noble" : "bookworm");
  const keyring = `/usr/share/keyrings/mongodb-server-${version}.gpg`;
  return [
    aptInstall(["curl", "ca-certificates", "gnupg"]),
    command("scarico la chiave del repository MongoDB", "curl", [
      "-fsSLo",
      MONGODB_ASC,
      `https://www.mongodb.com/static/pgp/server-${version}.asc`,
    ]),
    command("installo il keyring MongoDB", "gpg", [
      "--dearmor",
      "--yes",
      "-o",
      keyring,
      MONGODB_ASC,
    ]),
    {
      label: `configuro ${MONGODB_SOURCES_LIST}`,
      fn: async (append) => {
        writeFileSync(
          MONGODB_SOURCES_LIST,
          `deb [signed-by=${keyring}] https://repo.mongodb.org/apt/${distro} ${codename}/mongodb-org/${version} ${component}\n`,
        );
        append(`repository mongodb-org ${version} configurato per "${codename}"`);
      },
    },
  ];
}

/** MariaDB versionato arriva da deb.mariadb.org, che pubblica un repository
 * per ogni serie (10.11, 11.4, 11.8). Sources list unico per famiglia. */
function mariadbRepoSteps(version: string, os: OsRelease): JobStep[] {
  const distro = os.id === "ubuntu" ? "ubuntu" : "debian";
  const codename = os.codename || (os.id === "ubuntu" ? "noble" : "bookworm");
  return [
    aptInstall(["curl", "ca-certificates", "gnupg"]),
    command("scarico la chiave del repository MariaDB", "curl", [
      "-fsSLo",
      MARIADB_ASC,
      "https://mariadb.org/mariadb_release_signing_key.pgp",
    ]),
    command("installo il keyring MariaDB", "gpg", [
      "--dearmor",
      "--yes",
      "-o",
      MARIADB_KEYRING,
      MARIADB_ASC,
    ]),
    {
      label: `configuro ${MARIADB_SOURCES_LIST}`,
      fn: async (append) => {
        writeFileSync(
          MARIADB_SOURCES_LIST,
          `deb [signed-by=${MARIADB_KEYRING}] https://deb.mariadb.org/${version}/${distro} ${codename} main\n`,
        );
        append(`repository mariadb ${version} configurato per "${codename}"`);
      },
    },
  ];
}

/** MySQL non è nei repository Debian (e su Ubuntu è spesso datato): si usa
 * repo.mysql.com, che pubblica un component per canale ("mysql-8.0",
 * "mysql-8.4-lts"). Sources list unico per famiglia. */
function mysqlRepoSteps(channel: string, os: OsRelease): JobStep[] {
  const distro = os.id === "ubuntu" ? "ubuntu" : "debian";
  const codename = os.codename || (os.id === "ubuntu" ? "noble" : "bookworm");
  return [
    aptInstall(["curl", "ca-certificates", "gnupg"]),
    // Oracle pubblica la chiave con un suffisso d'anno e ne estende la
    // scadenza in un file nuovo (la -2023 è scaduta a ottobre 2025): se apt
    // segnala EXPKEYSIG va aggiornato il suffisso qui.
    command("scarico la chiave del repository MySQL", "curl", [
      "-fsSLo",
      MYSQL_ASC,
      "https://repo.mysql.com/RPM-GPG-KEY-mysql-2025",
    ]),
    command("installo il keyring MySQL", "gpg", [
      "--dearmor",
      "--yes",
      "-o",
      MYSQL_KEYRING,
      MYSQL_ASC,
    ]),
    {
      label: `configuro ${MYSQL_SOURCES_LIST}`,
      fn: async (append) => {
        writeFileSync(
          MYSQL_SOURCES_LIST,
          `deb [signed-by=${MYSQL_KEYRING}] https://repo.mysql.com/apt/${distro}/ ${codename} ${channel}\n`,
        );
        append(`repository mysql (${channel}) configurato per "${codename}"`);
      },
    },
  ];
}

function phpRecipe(version: string): AptRecipe {
  return {
    packages: [`php${version}-fpm`, `php${version}-cli`],
    statusPackage: `php${version}-fpm`,
    repoSteps: phpRepoSteps,
  };
}

function mariadbRecipe(version: string): AptRecipe {
  return {
    packages: ["mariadb-server"],
    statusPackage: "mariadb-server",
    versionPrefix: version,
    // i pacchetti mariadb portano l'epoch 1: ("1:11.4.12+maria~ubu2404")
    installVersionGlob: `1:${version}.*`,
    repoSteps: (os) => mariadbRepoSteps(version, os),
  };
}

function mysqlRecipe(version: string, channel: string): AptRecipe {
  return {
    packages: ["mysql-server"],
    statusPackage: "mysql-server",
    versionPrefix: version,
    installVersionGlob: `${version}.*`,
    repoSteps: (os) => mysqlRepoSteps(channel, os),
  };
}

function mongodbRecipe(version: string): AptRecipe {
  return {
    packages: ["mongodb-org"],
    statusPackage: "mongodb-org-server",
    versionPrefix: version,
    installVersionGlob: `${version}.*`,
    repoSteps: (os) => mongodbRepoSteps(version, os),
  };
}

const RECIPES: Record<AppId, AptRecipe> = {
  nginx: { packages: ["nginx"], statusPackage: "nginx", repoSteps: () => [] },
  apache: { packages: ["apache2"], statusPackage: "apache2", repoSteps: () => [] },
  openlitespeed: {
    packages: ["openlitespeed"],
    statusPackage: "openlitespeed",
    repoSteps: litespeedRepoSteps,
  },
  "php8.1": phpRecipe("8.1"),
  "php8.2": phpRecipe("8.2"),
  "php8.3": phpRecipe("8.3"),
  "php8.4": phpRecipe("8.4"),
  "mysql8.0": mysqlRecipe("8.0", "mysql-8.0"),
  "mysql8.4": mysqlRecipe("8.4", "mysql-8.4-lts"),
  "mariadb10.11": mariadbRecipe("10.11"),
  "mariadb11.4": mariadbRecipe("11.4"),
  "mariadb11.8": mariadbRecipe("11.8"),
  redis: { packages: ["redis-server"], statusPackage: "redis-server", repoSteps: () => [] },
  "mongodb7.0": mongodbRecipe("7.0"),
  "mongodb8.0": mongodbRecipe("8.0"),
};

export function aptRecipeFor(appId: AppId): AptRecipe {
  return RECIPES[appId];
}
