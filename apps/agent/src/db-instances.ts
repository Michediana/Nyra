import {
  APP_CATALOG,
  DbEngine,
  type DbDatabaseInfo,
  type DbInstance,
  type DbInstancesOperation,
  type DbInstancesResult,
} from "@nyra/protocol";
import type { AdapterOutcome } from "./adapters/agent-adapter.js";
import { query } from "./pkg/exec.js";
import { pkgAdapterMethods } from "./pkg/manager.js";

/** Un'unica query per nome, numero di tabelle e dimensione: la LEFT JOIN
 * include anche i database senza tabelle. Vale sia per MariaDB che MySQL. */
const SQL_DATABASES =
  "SELECT s.schema_name, COUNT(t.table_name), COALESCE(SUM(t.data_length + t.index_length), 0) " +
  "FROM information_schema.schemata s " +
  "LEFT JOIN information_schema.tables t ON t.table_schema = s.schema_name " +
  "GROUP BY s.schema_name ORDER BY s.schema_name";

/** L'agent gira come root: l'accesso passa dall'auth unix_socket/auth_socket
 * dei pacchetti Debian/Ubuntu (su macOS brew il root locale è senza password).
 * MariaDB 11 chiama il client `mariadb`; `mysql` resta come fallback compat. */
async function sqlDatabases(binaries: string[]): Promise<AdapterOutcome<DbDatabaseInfo[]>> {
  let lastError = "client SQL non trovato";
  for (const binary of binaries) {
    const result = await query(binary, ["-N", "-B", "-e", SQL_DATABASES]);
    if (result.code === 0) {
      const databases = result.stdout
        .split("\n")
        .map((line) => line.trim())
        .filter(Boolean)
        .flatMap((line) => {
          const [name, tables, size] = line.split("\t");
          if (!name) return [];
          return [
            {
              name,
              objectCount: Number(tables) || 0,
              sizeBytes: Number(size) || 0,
            },
          ];
        });
      return { ok: true, result: databases };
    }
    lastError = result.stderr.trim() || `${binary} è uscito con codice ${result.code}`;
  }
  return { ok: false, error: lastError };
}

async function redisDatabases(): Promise<AdapterOutcome<DbDatabaseInfo[]>> {
  const result = await query("redis-cli", ["INFO", "keyspace"]);
  if (result.code !== 0) {
    return {
      ok: false,
      error: result.stderr.trim() || `redis-cli è uscito con codice ${result.code}`,
    };
  }
  const databases: DbDatabaseInfo[] = [];
  for (const line of result.stdout.split("\n")) {
    // formato: "db0:keys=42,expires=0,avg_ttl=0"
    const match = line.trim().match(/^(db\d+):keys=(\d+)/);
    if (match?.[1] && match[2]) {
      databases.push({ name: match[1], objectCount: Number(match[2]), sizeBytes: null });
    }
  }
  return { ok: true, result: databases };
}

async function mongoDatabases(): Promise<AdapterOutcome<DbDatabaseInfo[]>> {
  // EJSON relaxed per avere numeri JSON puri (sizeOnDisk è un int64)
  const script =
    'EJSON.stringify(db.adminCommand("listDatabases").databases.map(d => ({' +
    "name: d.name, sizeOnDisk: d.sizeOnDisk, " +
    "collections: db.getSiblingDB(d.name).getCollectionNames().length" +
    "})), { relaxed: true })";
  const result = await query("mongosh", ["--quiet", "--eval", script]);
  if (result.code !== 0) {
    return {
      ok: false,
      error: result.stderr.trim() || `mongosh è uscito con codice ${result.code}`,
    };
  }
  try {
    const parsed = JSON.parse(result.stdout.trim()) as Array<{
      name?: string;
      sizeOnDisk?: number;
      collections?: number;
    }>;
    return {
      ok: true,
      result: parsed.flatMap((entry) =>
        typeof entry.name === "string"
          ? [
              {
                name: entry.name,
                objectCount: entry.collections ?? null,
                sizeBytes: entry.sizeOnDisk ?? null,
              },
            ]
          : [],
      ),
    };
  } catch {
    return { ok: false, error: "output inatteso da mongosh" };
  }
}

function databasesFor(engine: DbEngine): Promise<AdapterOutcome<DbDatabaseInfo[]>> {
  switch (engine) {
    case "mariadb":
      return sqlDatabases(["mariadb", "mysql"]);
    case "mysql":
      return sqlDatabases(["mysql"]);
    case "redis":
      return redisDatabases();
    case "mongodb":
      return mongoDatabases();
  }
}

/** Dati finti per lo sviluppo della UI senza engine reali installati. */
function simulatedInstances(): DbInstancesResult {
  return {
    instances: [
      {
        engine: "mariadb",
        appId: "mariadb11.4",
        name: "MariaDB 11.4 LTS",
        version: "1:11.4.5+maria~deb12",
        serviceState: "active",
        ok: true,
        error: null,
        databases: [
          { name: "information_schema", objectCount: 79, sizeBytes: 0 },
          { name: "mysql", objectCount: 31, sizeBytes: 2_490_368 },
          { name: "wordpress", objectCount: 12, sizeBytes: 18_874_368 },
        ],
      },
      {
        engine: "redis",
        appId: "redis",
        name: "Redis",
        version: "7.4.2-1",
        serviceState: "active",
        ok: true,
        error: null,
        databases: [{ name: "db0", objectCount: 128, sizeBytes: null }],
      },
    ],
  };
}

export const dbAdapterMethods = {
  async dbInstances(
    _operation: DbInstancesOperation,
  ): Promise<AdapterOutcome<DbInstancesResult>> {
    if (process.env.NYRA_PKG_SIMULATE === "1") {
      return { ok: true, result: simulatedInstances() };
    }

    const status = await pkgAdapterMethods.pkgStatus({ type: "pkg.status", payload: {} });
    if (!status.ok) {
      return status;
    }
    const statusById = new Map(status.result.apps.map((app) => [app.id, app]));

    const instances: DbInstance[] = [];
    for (const entry of APP_CATALOG) {
      if (entry.category !== "database") continue;
      const appStatus = statusById.get(entry.id);
      if (!appStatus?.installed) continue;
      const engine = DbEngine.safeParse(entry.family);
      if (!engine.success) continue;

      const databases = await databasesFor(engine.data);
      instances.push({
        engine: engine.data,
        appId: entry.id,
        name: entry.name,
        version: appStatus.installedVersion,
        serviceState: appStatus.serviceState,
        ok: databases.ok,
        error: databases.ok ? null : databases.error,
        databases: databases.ok ? databases.result : [],
      });
    }
    return { ok: true, result: { instances } };
  },
};
