import { Link, useRevalidator } from "react-router";
import { DatabaseIcon, RefreshCwIcon } from "lucide-react";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs";
import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/database";

// Tipi speculari a @nyra/protocol (db.ts): duplicati per non trascinare zod
// nel bundle client, come le altre pagine.
type DbEngine = "mariadb" | "mysql" | "redis" | "mongodb";

type DbDatabaseInfo = {
  name: string;
  objectCount: number | null;
  sizeBytes: number | null;
};

type DbInstance = {
  engine: DbEngine;
  appId: string;
  name: string;
  version: string | null;
  serviceState: "active" | "inactive" | "failed" | "unknown" | null;
  ok: boolean;
  error: string | null;
  databases: DbDatabaseInfo[];
};

const OBJECT_LABELS: Record<DbEngine, string> = {
  mariadb: "Tabelle",
  mysql: "Tabelle",
  redis: "Chiavi",
  mongodb: "Collezioni",
};

export async function loader({ request }: Route.LoaderArgs) {
  const response = await apiFetch(request, "/api/db/instances");
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      instances: [] as DbInstance[],
      error: body?.error ?? `impossibile leggere le istanze (HTTP ${response.status})`,
    };
  }
  const data = (await response.json()) as { instances: DbInstance[] };
  return { instances: data.instances, error: null };
}

function formatSize(bytes: number | null): string {
  if (bytes === null) return "—";
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = bytes;
  let unit = "B";
  for (const next of units) {
    if (value < 1024) break;
    value /= 1024;
    unit = next;
  }
  return `${value.toFixed(value >= 100 ? 0 : 1)} ${unit}`;
}

function ServiceBadge({ state }: { state: DbInstance["serviceState"] }) {
  if (state === "active") {
    return (
      <Badge variant="secondary" className="text-emerald-600 dark:text-emerald-400">
        servizio attivo
      </Badge>
    );
  }
  if (state === "failed") {
    return <Badge variant="destructive">servizio in errore</Badge>;
  }
  if (state === "inactive") {
    return <Badge variant="outline">servizio fermo</Badge>;
  }
  return null;
}

export default function DatabaseInstances({ loaderData }: Route.ComponentProps) {
  const { instances, error } = loaderData;
  const revalidator = useRevalidator();

  if (error) {
    return (
      <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
        {error}
      </div>
    );
  }

  if (instances.length === 0) {
    return (
      <Empty className="flex-1 rounded-xl border border-dashed">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <DatabaseIcon />
          </EmptyMedia>
          <EmptyTitle>Nessun database installato</EmptyTitle>
          <EmptyDescription>
            Installa MariaDB, MySQL, Redis o MongoDB dall&apos;
            <Link to="/apps" className="underline underline-offset-4">
              App Store
            </Link>{" "}
            per vederne le istanze qui.
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <div className="flex flex-1 flex-col gap-4">
      <Tabs defaultValue={instances[0]?.appId} className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <TabsList>
            {instances.map((instance) => (
              <TabsTrigger key={instance.appId} value={instance.appId}>
                {instance.name}
              </TabsTrigger>
            ))}
          </TabsList>
          <Button
            variant="outline"
            size="sm"
            disabled={revalidator.state !== "idle"}
            onClick={() => revalidator.revalidate()}
          >
            <RefreshCwIcon data-icon="inline-start" />
            {revalidator.state !== "idle" ? "Aggiorno…" : "Aggiorna"}
          </Button>
        </div>

        {instances.map((instance) => (
          <TabsContent key={instance.appId} value={instance.appId}>
            <Card>
              <CardHeader>
                <CardTitle className="flex flex-wrap items-center gap-2">
                  {instance.name}
                  <ServiceBadge state={instance.serviceState} />
                </CardTitle>
                <CardDescription>
                  {instance.version ? `Versione ${instance.version}` : null}
                </CardDescription>
              </CardHeader>
              <CardContent>
                {!instance.ok ? (
                  <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
                    Impossibile interrogare l&apos;istanza: {instance.error ?? "errore sconosciuto"}
                  </div>
                ) : instance.databases.length === 0 ? (
                  <p className="text-sm text-muted-foreground">
                    Nessun database presente su questa istanza.
                  </p>
                ) : (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Nome</TableHead>
                        <TableHead className="text-right">
                          {OBJECT_LABELS[instance.engine]}
                        </TableHead>
                        <TableHead className="text-right">Dimensione</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {instance.databases.map((database) => (
                        <TableRow key={database.name}>
                          <TableCell className="font-medium">{database.name}</TableCell>
                          <TableCell className="text-right tabular-nums">
                            {database.objectCount ?? "—"}
                          </TableCell>
                          <TableCell className="text-right tabular-nums">
                            {formatSize(database.sizeBytes)}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )}
              </CardContent>
            </Card>
          </TabsContent>
        ))}
      </Tabs>
    </div>
  );
}
