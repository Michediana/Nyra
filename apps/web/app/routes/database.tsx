import { useCallback, useState } from "react";
import { Link, useRevalidator, useRouteLoaderData } from "react-router";
import { DatabaseIcon, PencilIcon, PlusIcon, RefreshCwIcon, Trash2Icon } from "lucide-react";
import {
  CredentialsDialog,
  NewDatabaseDialog,
  UserDialog,
  type Credentials,
} from "~/components/db-dialogs";
import { JobLogDialog } from "~/components/job-log-dialog";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Checkbox } from "~/components/ui/checkbox";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import { Label } from "~/components/ui/label";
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
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/database";

// Tipi speculari a @nyra/protocol (db.ts): duplicati per non trascinare zod
// nel bundle client, come le altre pagine.
type DbEngine = "mariadb" | "mysql" | "postgresql" | "redis" | "mongodb";

type DbDatabaseInfo = {
  name: string;
  objectCount: number | null;
  sizeBytes: number | null;
  /** del programma stesso */
  system: boolean;
};

export type DbUser = {
  name: string;
  scope: string;
  databases: string[];
  allDatabases: boolean;
  managed: boolean;
};

export type DbInstance = {
  engine: DbEngine;
  appId: string;
  name: string;
  version: string | null;
  serviceState: "active" | "inactive" | "failed" | "unknown" | null;
  /** installata sotto /nyra */
  managed: boolean;
  ok: boolean;
  error: string | null;
  port: number | null;
  users: DbUser[];
  databases: DbDatabaseInfo[];
};

const OBJECT_LABELS: Record<DbEngine, string> = {
  mariadb: "Tabelle",
  mysql: "Tabelle",
  postgresql: "Tabelle",
  redis: "Chiavi",
  mongodb: "Collezioni",
};

export async function clientLoader() {
  const response = await apiFetch("/api/db/instances");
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

/** In Redis non ci sono database con nome, né utenti da creare. */
const canManage = (instance: DbInstance) => instance.managed && instance.engine !== "redis";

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
  const { revalidate } = revalidator;
  const isAdmin =
    useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role === "admin";
  const [creating, setCreating] = useState<DbInstance | null>(null);
  const [editing, setEditing] = useState<{ instance: DbInstance; user: DbUser | null } | null>(null);
  const [credentials, setCredentials] = useState<Credentials | null>(null);
  const [deleting, setDeleting] = useState<{
    instance: DbInstance;
    kind: "database" | "user";
    name: string;
  } | null>(null);
  const [backup, setBackup] = useState(true);
  const [failure, setFailure] = useState<string | null>(null);
  const [job, setJob] = useState<{ id: string; title: string } | null>(null);
  const [jobOpen, setJobOpen] = useState(false);
  const refresh = useCallback(() => void revalidate(), [revalidate]);

  /** L'istanza com'è ora: la finestra può essersi aperta prima dell'aggiornamento. */
  const current = (instance: DbInstance) =>
    instances.find((item) => item.appId === instance.appId) ?? instance;

  /** Restituisce l'errore, null se è andata bene. */
  const submit = async (path: string, payload: object, title?: string): Promise<string | null> => {
    try {
      const response = await apiFetch(`/api/db/${path}`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify(payload),
      });
      const body = (await response.json().catch(() => null)) as
        | { jobId?: string; error?: string }
        | null;
      if (!response.ok) return body?.error ?? `operazione fallita (HTTP ${response.status})`;
      if (body?.jobId && title) {
        setJob({ id: body.jobId, title });
        setJobOpen(true);
      } else {
        refresh();
      }
      return null;
    } catch {
      return "server non raggiungibile";
    }
  };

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
            Installa MariaDB, MySQL, PostgreSQL, Redis o MongoDB dall&apos;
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
      {failure ? (
        <div
          role="alert"
          className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive"
        >
          {failure}
        </div>
      ) : null}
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
          <TabsContent
            key={instance.appId}
            value={instance.appId}
            className="flex flex-col gap-4"
          >
            <Card>
              <CardHeader>
                <CardTitle className="flex flex-wrap items-center gap-2">
                  {instance.name}
                  <ServiceBadge state={instance.serviceState} />
                </CardTitle>
                <CardDescription>
                  {[
                    instance.version ? `Versione ${instance.version}` : null,
                    instance.port ? `127.0.0.1, porta ${instance.port}` : null,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </CardDescription>
                {canManage(instance) ? (
                  <CardAction>
                    <Button
                      size="sm"
                      disabled={!isAdmin || !instance.ok}
                      onClick={() => setCreating(instance)}
                    >
                      <PlusIcon data-icon="inline-start" />
                      Nuovo database
                    </Button>
                  </CardAction>
                ) : null}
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
                        {canManage(instance) ? (
                          <TableHead className="w-10">
                            <span className="sr-only">Azioni</span>
                          </TableHead>
                        ) : null}
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {instance.databases.map((database) => (
                        <TableRow key={database.name}>
                          <TableCell className="font-medium">
                            {database.name}{" "}
                            {database.system ? (
                              <span className="font-normal text-muted-foreground">di sistema</span>
                            ) : null}
                          </TableCell>
                          <TableCell className="text-right tabular-nums">
                            {database.objectCount ?? "—"}
                          </TableCell>
                          <TableCell className="text-right tabular-nums">
                            {formatSize(database.sizeBytes)}
                          </TableCell>
                          {canManage(instance) ? (
                            <TableCell>
                              {database.system ? null : (
                                <Button
                                  variant="ghost"
                                  size="icon"
                                  className="text-destructive"
                                  disabled={!isAdmin}
                                  aria-label={`Elimina il database ${database.name}`}
                                  onClick={() => {
                                    setBackup(true);
                                    setDeleting({ instance, kind: "database", name: database.name });
                                  }}
                                >
                                  <Trash2Icon />
                                </Button>
                              )}
                            </TableCell>
                          ) : null}
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )}
                {instance.managed && instance.engine === "redis" ? (
                  <p className="mt-4 text-xs text-muted-foreground">
                    In Redis i database sono numerati e la password è una sola per tutta
                    l&apos;istanza: è in /nyra/etc/redis/{instance.appId.split("@")[1]}/redis.conf.
                  </p>
                ) : null}
              </CardContent>
            </Card>
            {canManage(instance) && instance.ok ? (
              <Card>
                <CardHeader>
                  <CardTitle>Utenti</CardTitle>
                  <CardDescription>Con cui i siti entrano nei database</CardDescription>
                  <CardAction>
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={!isAdmin}
                      onClick={() => setEditing({ instance, user: null })}
                    >
                      <PlusIcon data-icon="inline-start" />
                      Nuovo utente
                    </Button>
                  </CardAction>
                </CardHeader>
                <CardContent>
                  {instance.users.length === 0 ? (
                    <p className="text-sm text-muted-foreground">Nessun utente.</p>
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>Nome</TableHead>
                          <TableHead>Database</TableHead>
                          <TableHead className="w-20">
                            <span className="sr-only">Azioni</span>
                          </TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {instance.users.map((user) => (
                          <TableRow key={`${user.name}@${user.scope}`}>
                            <TableCell className="font-medium">
                              {user.name || "(senza nome)"}
                              {user.managed ? null : (
                                <span className="font-normal text-muted-foreground">
                                  {" "}
                                  @{user.scope}, creato fuori da Nyra
                                </span>
                              )}
                            </TableCell>
                            <TableCell className="whitespace-normal">
                              {user.allDatabases ? (
                                <Badge variant="outline">tutti</Badge>
                              ) : user.databases.length === 0 ? (
                                <span className="text-muted-foreground">nessuno</span>
                              ) : (
                                user.databases.join(", ")
                              )}
                            </TableCell>
                            <TableCell>
                              {user.managed ? (
                                <div className="flex justify-end">
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    disabled={!isAdmin}
                                    aria-label={`Modifica l'utente ${user.name}`}
                                    onClick={() => setEditing({ instance, user })}
                                  >
                                    <PencilIcon />
                                  </Button>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    className="text-destructive"
                                    disabled={!isAdmin}
                                    aria-label={`Elimina l'utente ${user.name}`}
                                    onClick={() =>
                                      setDeleting({ instance, kind: "user", name: user.name })
                                    }
                                  >
                                    <Trash2Icon />
                                  </Button>
                                </div>
                              ) : null}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                </CardContent>
              </Card>
            ) : null}
          </TabsContent>
        ))}
      </Tabs>

      {creating ? (
        <NewDatabaseDialog
          instance={current(creating)}
          submit={submit}
          onClose={() => setCreating(null)}
          onCreated={(created) => {
            setCreating(null);
            setCredentials(created);
          }}
        />
      ) : null}
      {editing ? (
        <UserDialog
          instance={current(editing.instance)}
          user={editing.user}
          submit={submit}
          onClose={() => setEditing(null)}
          onSaved={(saved) => {
            setEditing(null);
            setCredentials(saved);
          }}
        />
      ) : null}
      {credentials ? (
        <CredentialsDialog credentials={credentials} onClose={() => setCredentials(null)} />
      ) : null}

      <AlertDialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Eliminare {deleting?.kind === "user" ? "l'utente" : "il database"} {deleting?.name}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {deleting?.kind === "user"
                ? "I siti che lo usano non potranno più entrare nel database. I dati restano."
                : "I siti che lo usano smetteranno di funzionare. I suoi utenti restano, ma perdono l'accesso: se poi lo ripristini, andrà ridato."}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleting?.kind === "database" ? (
            <Label className="font-normal">
              <Checkbox checked={backup} onCheckedChange={(value) => setBackup(value === true)} />
              Prima salvane un backup (consigliato)
            </Label>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (!deleting) return;
                const { instance, kind, name } = deleting;
                const operation =
                  kind === "user"
                    ? submit("users/delete", { instanceId: instance.appId, username: name })
                    : submit(
                        "databases/delete",
                        { instanceId: instance.appId, name, backup },
                        `Eliminazione — ${name}`,
                      );
                setDeleting(null);
                void operation.then(setFailure);
              }}
            >
              Elimina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <JobLogDialog
        open={jobOpen}
        onOpenChange={setJobOpen}
        jobId={job?.id ?? null}
        title={job?.title ?? ""}
        pollPath="/api/stack/job"
        onSettled={refresh}
      />
    </div>
  );
}
