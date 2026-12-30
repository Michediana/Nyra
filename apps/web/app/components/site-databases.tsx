import { useState } from "react";
import { Link } from "react-router";
import {
  ArchiveIcon,
  DatabaseIcon,
  KeyRoundIcon,
  LinkIcon,
  MoreHorizontalIcon,
  PlusIcon,
  UnlinkIcon,
} from "lucide-react";
import {
  CredentialsDialog,
  NewDatabaseDialog,
  UserDialog,
  type Credentials,
  type Submit,
} from "~/components/db-dialogs";
import { JobLogDialog } from "~/components/job-log-dialog";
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import {
  linkableDatabases,
  suggestDatabaseName,
  usableInstances,
  useDatabaseInstances,
} from "~/lib/databases";
import { post, type Site, type SiteDatabase } from "~/lib/sites";
import type { DbInstance, DbUser } from "~/routes/database";

export function SiteDatabases({
  site,
  isAdmin,
  canOperate,
  onChange,
}: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
  /** I collegamenti del sito sono cambiati. */
  onChange: () => void;
}) {
  const { instances, error, reload } = useDatabaseInstances();
  const [creating, setCreating] = useState<DbInstance | null>(null);
  const [editing, setEditing] = useState<{ instance: DbInstance; user: DbUser } | null>(null);
  const [credentials, setCredentials] = useState<Credentials | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [job, setJob] = useState<{ id: string; name: string } | null>(null);
  const [jobOpen, setJobOpen] = useState(false);
  const usable = usableInstances(instances ?? []);
  const linkable = linkableDatabases(instances ?? [], site.databases);

  const refresh = () => {
    onChange();
    void reload();
  };

  const change = async (action: "link" | "unlink", { instanceId, name }: SiteDatabase) => {
    const result = await post(`/api/sites/databases/${action}`, {
      domain: site.domain,
      instanceId,
      name,
    });
    setFailure(result.error);
    refresh();
  };

  const submit: Submit = async (path, payload) => {
    const { error } = await post(`/api/db/${path}`, payload);
    if (error) return error;
    if (path === "databases/create") {
      // il database c'è: se non si collega lo dice change, e i dati di accesso
      // vanno mostrati comunque
      await change("link", payload as SiteDatabase);
    } else {
      setFailure(null);
      refresh();
    }
    return null;
  };

  const backup = async ({ instanceId, name }: SiteDatabase) => {
    const result = await post("/api/db/backups/create", { instanceId, database: name });
    setFailure(result.error);
    if (result.jobId) {
      setJob({ id: result.jobId, name });
      setJobOpen(true);
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Database</CardTitle>
        <CardDescription>
          Quelli usati da questo sito. Il collegamento serve a ritrovarli: i dati di accesso vanno
          scritti nel sito.
        </CardDescription>
        {isAdmin && usable.length > 0 ? (
          <CardAction className="flex flex-wrap justify-end gap-2">
            {linkable.length > 0 ? (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="outline" size="sm">
                    <LinkIcon data-icon="inline-start" />
                    Collega esistente
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="max-h-80 w-auto overflow-y-auto">
                  {linkable.map((item) => (
                    <DropdownMenuItem
                      key={`${item.instanceId}/${item.name}`}
                      onSelect={() => void change("link", item)}
                    >
                      {item.name}
                      <span className="text-muted-foreground">{item.instanceName}</span>
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}
            {usable.length === 1 ? (
              <Button size="sm" onClick={() => setCreating(usable[0] ?? null)}>
                <PlusIcon data-icon="inline-start" />
                Nuovo database
              </Button>
            ) : (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button size="sm">
                    <PlusIcon data-icon="inline-start" />
                    Nuovo database
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-auto">
                  {usable.map((instance) => (
                    <DropdownMenuItem key={instance.appId} onSelect={() => setCreating(instance)}>
                      in {instance.name}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </CardAction>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {(failure ?? error) ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {failure ?? error}
          </p>
        ) : null}
        {site.databases.length === 0 ? (
          <p className="text-sm text-muted-foreground">Nessun database collegato.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Nome</TableHead>
                <TableHead>Dove</TableHead>
                <TableHead>Utenti</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">Azioni</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {site.databases.map((item) => {
                const instance = instances?.find((other) => other.appId === item.instanceId);
                const present = instance?.databases.some((other) => other.name === item.name);
                const users =
                  instance?.users.filter((user) => user.databases.includes(item.name)) ?? [];
                return (
                  <TableRow key={`${item.instanceId}/${item.name}`}>
                    <TableCell className="font-medium">
                      <span className="flex items-center gap-2">
                        <DatabaseIcon className="size-4 text-muted-foreground" />
                        {item.name}
                        {instances === null || present ? null : (
                          <Badge variant="destructive">
                            {!instance
                              ? "istanza non installata"
                              : instance.ok
                                ? "non esiste più"
                                : "istanza non raggiungibile"}
                          </Badge>
                        )}
                      </span>
                    </TableCell>
                    <TableCell>
                      {instance?.name ?? item.instanceId}
                      {instance?.port ? (
                        <span className="text-muted-foreground"> · 127.0.0.1:{instance.port}</span>
                      ) : null}
                    </TableCell>
                    <TableCell>
                      {users.map((user) => user.name).join(", ") || (
                        <span className="text-muted-foreground">
                          {instances === null ? "…" : "nessuno"}
                        </span>
                      )}
                    </TableCell>
                    <TableCell>
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button variant="ghost" size="icon" className="size-8">
                            <MoreHorizontalIcon />
                            <span className="sr-only">Azioni per {item.name}</span>
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end" className="w-auto">
                          <DropdownMenuItem
                            disabled={!canOperate || !present}
                            onSelect={() => void backup(item)}
                          >
                            <ArchiveIcon />
                            Fai un backup ora
                          </DropdownMenuItem>
                          {instance
                            ? users
                                .filter((user) => user.managed)
                                .map((user) => (
                                  <DropdownMenuItem
                                    key={user.name}
                                    disabled={!isAdmin}
                                    onSelect={() => setEditing({ instance, user })}
                                  >
                                    <KeyRoundIcon />
                                    Accessi e password di {user.name}
                                  </DropdownMenuItem>
                                ))
                            : null}
                          <DropdownMenuItem
                            disabled={!isAdmin}
                            onSelect={() => void change("unlink", item)}
                          >
                            <UnlinkIcon />
                            Scollega (il database resta)
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
        <p className="text-xs text-muted-foreground">
          {instances !== null && usable.length === 0 ? (
            <>
              Per creare un database serve MariaDB, MySQL, PostgreSQL o MongoDB, installato dall&apos;
              <Link to="/apps" className="font-medium underline underline-offset-4">
                App Store
              </Link>{" "}
              e in esecuzione.
            </>
          ) : (
            <>
              Per eliminare un database vai in{" "}
              <Link to="/database" className="font-medium underline underline-offset-4">
                Istanze
              </Link>
              ; le copie sono in{" "}
              <Link to="/backups" className="font-medium underline underline-offset-4">
                Backup
              </Link>
              .
            </>
          )}
        </p>
      </CardContent>

      {creating ? (
        <NewDatabaseDialog
          instance={creating}
          defaultName={suggestDatabaseName(site.domain, creating)}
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
          instance={editing.instance}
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
      <JobLogDialog
        open={jobOpen}
        onOpenChange={setJobOpen}
        jobId={job?.id ?? null}
        title={`Backup — ${job?.name ?? ""}`}
        pollPath="/api/db/backups/job"
      />
    </Card>
  );
}
