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
const MONGODB_VERSION = "8.0";
const MONGODB_ASC = "/tmp/nyra-mongodb-server.asc";
const MONGODB_KEYRING = `/usr/share/keyrings/mongodb-server-${MONGODB_VERSION}.gpg`;
const MONGODB_SOURCES_LIST = "/etc/apt/sources.list.d/nyra-mongodb-org.list";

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
 * che pubblica canali separati per distribuzione e codename. */
function mongodbRepoSteps(os: OsRelease): JobStep[] {
  const distro = os.id === "ubuntu" ? "ubuntu" : "debian";
  const component = os.id === "ubuntu" ? "multiverse" : "main";
  const codename = os.codename || (os.id === "ubuntu" ? "noble" : "bookworm");
  return [
    aptInstall(["curl", "ca-certificates", "gnupg"]),
    command("scarico la chiave del repository MongoDB", "curl", [
      "-fsSLo",
      MONGODB_ASC,
      `https://www.mongodb.com/static/pgp/server-${MONGODB_VERSION}.asc`,
    ]),
    command("installo il keyring MongoDB", "gpg", [
      "--dearmor",
      "--yes",
      "-o",
      MONGODB_KEYRING,
      MONGODB_ASC,
    ]),
    {
      label: `configuro ${MONGODB_SOURCES_LIST}`,
      fn: async (append) => {
        writeFileSync(
          MONGODB_SOURCES_LIST,
          `deb [signed-by=${MONGODB_KEYRING}] https://repo.mongodb.org/apt/${distro} ${codename}/mongodb-org/${MONGODB_VERSION} ${component}\n`,
        );
        append(`repository mongodb-org ${MONGODB_VERSION} configurato per "${codename}"`);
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
  // Nei repository Debian mysql-server non esiste (c'è solo MariaDB): senza
  // repoSteps né candidato apt, l'app risulterà "non disponibile" da sola.
  mysql: { packages: ["mysql-server"], statusPackage: "mysql-server", repoSteps: () => [] },
  mariadb: {
    packages: ["mariadb-server"],
    statusPackage: "mariadb-server",
    repoSteps: () => [],
  },
  redis: { packages: ["redis-server"], statusPackage: "redis-server", repoSteps: () => [] },
  mongodb: {
    packages: ["mongodb-org"],
    statusPackage: "mongodb-org-server",
    repoSteps: mongodbRepoSteps,
  },
};

export function aptRecipeFor(appId: AppId): AptRecipe {
  return RECIPES[appId];
}
