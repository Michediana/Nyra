import { useCallback, useState } from "react";
import { Link, useRevalidator, useRouteLoaderData } from "react-router";
import {
  ArchiveIcon,
  CalendarClockIcon,
  CloudDownloadIcon,
  DownloadIcon,
  EllipsisIcon,
  RotateCcwIcon,
  SaveIcon,
  Trash2Icon,
} from "lucide-react";
import { RemoteCard, type Remote } from "~/components/backup-remote";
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
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Checkbox } from "~/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { apiFetch } from "~/lib/api";
import { formatBytes } from "~/lib/format";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/backups";

// Tipi speculari a @nyra/protocol (db.ts), come nelle altre pagine.
type Backup = {
  id: string;
  instanceId: string;
  engine: string;
  series: string;
  database: string | null;
  sizeBytes: number;
  createdAt: string;
  origin: "manual" | "scheduled" | "restore" | "delete";
  /** su questo server */
  local: boolean;
  /** fuori, secondo l'ultimo elenco letto */
  remote: boolean;
};

type Schedule = {
  instanceId: string;
  enabled: boolean;
  hour: number;
  keep: number;
  lastSuccess: string | null;
  lastAttempt: string | null;
  lastError: string | null;
};

type Instance = {
  engine: string;
  appId: string;
  name: string;
  managed: boolean;
  ok: boolean;
  error: string | null;
  databases: { name: string; system: boolean }[];
};

const ORIGINS: Record<Backup["origin"], string> = {
  manual: "manuale",
  scheduled: "pianificato",
  restore: "prima di un ripristino",
  delete: "prima dell'eliminazione",
};

/** Le copie verso l'esterno hanno una coda a parte. */
const STACK_JOBS = "/api/stack/job";
const COPY_JOBS = "/api/db/backups/job";

/** Le voci di Select non possono avere valore vuoto; nessun nome usa l'asterisco. */
const ALL = "*";

const formatTime = (date: string) =>
  new Date(date).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });

const formatHour = (hour: number) => `${String(hour).padStart(2, "0")}:00`;

const compareSeries = (a: string, b: string) => a.localeCompare(b, "en", { numeric: true });

async function read<T>(path: string): Promise<T> {
  const response = await apiFetch(path);
  const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
  if (!response.ok || !body) {
    throw new Error(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
  }
  return body;
}

export async function clientLoader() {
  try {
    const [list, databases] = await Promise.all([
      read<{
        backups: Backup[];
        schedules: Schedule[];
        timeZone: string;
        remote: Remote | null;
      }>("/api/db/backups"),
      read<{ instances: Instance[] }>("/api/db/instances"),
    ]);
    return {
      ...list,
      instances: databases.instances.filter((instance) => instance.managed),
      error: null,
    };
  } catch (error) {
    return {
      backups: [] as Backup[],
      schedules: [] as Schedule[],
      timeZone: "",
      remote: null,
      instances: [] as Instance[],
      error: error instanceof Error ? error.message : "server non raggiungibile",
    };
  }
}

export default function Backups({ loaderData }: Route.ComponentProps) {
  const { backups, schedules, timeZone, remote, instances, error } = loaderData;
  const role = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role;
  const isAdmin = role === "admin";
  const canCreate = isAdmin || role === "operator";
  const { revalidate } = useRevalidator();

  const [failure, setFailure] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [job, setJob] = useState<{ id: string; title: string; path: string } | null>(null);
  const [jobOpen, setJobOpen] = useState(false);
  const [saveTarget, setSaveTarget] = useState<{ instance: Instance; database: string } | null>(null);
  const [plan, setPlan] = useState<{
    instance: Instance;
    enabled: boolean;
    hour: number;
    keep: string;
  } | null>(null);
  const [restore, setRestore] = useState<{ backup: Backup; instanceId: string } | null>(null);
  const [deleting, setDeleting] = useState<{ backup: Backup; remote: boolean } | null>(null);
  const [filter, setFilter] = useState("");

  const refresh = useCallback(() => void revalidate(), [revalidate]);

  const openJob = (id: string, title: string, path: string) => {
    setJob({ id, title, path });
    setJobOpen(true);
  };

  /** Invia un'operazione; quelle lunghe aprono il log del job. */
  const send = async (operation: string, payload: object, title?: string) => {
    setBusy(true);
    setFailure(null);
    try {
      const response = await apiFetch(`/api/db/backups/${operation}`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify(payload),
      });
      const body = (await response.json().catch(() => null)) as
        | { jobId?: string; error?: string }
        | null;
      if (!response.ok) {
        setFailure(body?.error ?? `operazione fallita (HTTP ${response.status})`);
      } else if (body?.jobId && title) {
        openJob(body.jobId, title, operation === "fetch" ? COPY_JOBS : STACK_JOBS);
      } else {
        await revalidate();
      }
    } catch {
      setFailure("server non raggiungibile");
    } finally {
      setBusy(false);
    }
  };

  const nameOf = (id: string) =>
    instances.find((instance) => instance.appId === id)?.name ?? `${id} (non installato)`;
  const userDatabases = (instance: Instance) =>
    instance.databases.filter((database) => !database.system);
  const targetsOf = (backup: Backup) =>
    instances.filter(
      (instance) =>
        instance.engine === backup.engine &&
        compareSeries(instance.appId.split("@")[1] ?? "", backup.series) >= 0,
    );
  const subject = (backup: Backup) => backup.database ?? "tutti i dati";

  // anche le istanze disinstallate possono avere ancora dei backup
  const sources = [...new Set(backups.map((backup) => backup.instanceId))].sort();
  const listed = backups.filter((backup) => !sources.includes(filter) || backup.instanceId === filter);
  const total = backups.reduce((sum, backup) => sum + (backup.local ? backup.sizeBytes : 0), 0);
  const showPlace = remote !== null || backups.some((backup) => backup.remote);
  const keep = Number(plan?.keep);
  const keepValid = Number.isInteger(keep) && keep >= 1 && keep <= 365;

  if (!error && instances.length === 0 && backups.length === 0 && !remote && !isAdmin) {
    return (
      <Empty className="flex-1 rounded-xl border border-dashed">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <ArchiveIcon />
          </EmptyMedia>
          <EmptyTitle>Nessun database da salvare</EmptyTitle>
          <EmptyDescription>
            I backup riguardano i database installati dall&apos;
            <Link to="/apps" className="underline underline-offset-4">
              App Store
            </Link>
            .
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <div className="flex flex-1 flex-col gap-6">
      {(error ?? failure) ? (
        <div
          role="alert"
          className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive"
        >
          {error ?? failure}
        </div>
      ) : null}

      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {instances.map((instance) => {
          const schedule = schedules.find((item) => item.instanceId === instance.appId);
          return (
            <Card key={instance.appId} className="flex flex-col">
              <CardHeader>
                <CardTitle>{instance.name}</CardTitle>
                <CardDescription>
                  {schedule?.enabled
                    ? `Ogni giorno alle ${formatHour(schedule.hour)} (${timeZone}, ora del server) · ne tiene ${schedule.keep} per database`
                    : "Nessun backup automatico"}
                </CardDescription>
              </CardHeader>
              <CardContent className="flex flex-1 flex-col gap-1 text-sm">
                {!instance.ok ? (
                  <p className="text-destructive">Il database non risponde: {instance.error}</p>
                ) : null}
                {schedule?.lastError ? (
                  <p className="text-destructive">
                    Ultimo backup automatico non riuscito
                    {schedule.lastAttempt ? ` (${formatTime(schedule.lastAttempt)})` : ""}:{" "}
                    {schedule.lastError}
                  </p>
                ) : null}
                {schedule?.lastSuccess ? (
                  <p className="text-xs text-muted-foreground">
                    Ultimo automatico riuscito: {formatTime(schedule.lastSuccess)}
                  </p>
                ) : null}
              </CardContent>
              <CardFooter className="flex flex-wrap gap-2">
                <Button
                  size="sm"
                  disabled={!canCreate || busy || !instance.ok}
                  onClick={() => setSaveTarget({ instance, database: "" })}
                >
                  <SaveIcon data-icon="inline-start" />
                  Salva ora
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!isAdmin || busy}
                  onClick={() =>
                    setPlan({
                      instance,
                      enabled: schedule?.enabled ?? true,
                      hour: schedule?.hour ?? 3,
                      keep: String(schedule?.keep ?? 7),
                    })
                  }
                >
                  <CalendarClockIcon data-icon="inline-start" />
                  Pianifica
                </Button>
              </CardFooter>
            </Card>
          );
        })}
      </div>

      {error ? null : (
        <RemoteCard
          remote={remote}
          isAdmin={isAdmin}
          canSync={canCreate}
          onJob={(id, title) => openJob(id, title, COPY_JOBS)}
          onChanged={refresh}
        />
      )}

      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-lg font-semibold">
            Backup salvati{" "}
            {backups.length > 0 ? (
              <span className="text-sm font-normal text-muted-foreground">
                {backups.length} · {formatBytes(total)} su questo server
              </span>
            ) : null}
          </h2>
          {sources.length > 1 ? (
            <Select
              value={filter || ALL}
              onValueChange={(value) => setFilter(value === ALL ? "" : value)}
            >
              <SelectTrigger aria-label="Mostra i backup di" className="w-full sm:w-56">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value={ALL}>Tutte le istanze</SelectItem>
                  {sources.map((id) => (
                    <SelectItem key={id} value={id}>
                      {nameOf(id)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : null}
        </div>
        <p className="text-sm text-muted-foreground">
          I file su questo server sono in /nyra/backups. Utenti e password dei database non sono
          inclusi.
        </p>
        {listed.length === 0 ? (
          <p className="rounded-lg border border-dashed px-4 py-8 text-center text-sm text-muted-foreground">
            Nessun backup.
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Database</TableHead>
                <TableHead>Istanza</TableHead>
                <TableHead>Data</TableHead>
                <TableHead>Origine</TableHead>
                {showPlace ? <TableHead>Dove</TableHead> : null}
                <TableHead className="text-right">Dimensione</TableHead>
                <TableHead className="w-10">
                  <span className="sr-only">Azioni</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {listed.map((backup) => (
                <TableRow key={backup.id}>
                  <TableCell className="font-medium">{subject(backup)}</TableCell>
                  <TableCell>{nameOf(backup.instanceId)}</TableCell>
                  <TableCell>{formatTime(backup.createdAt)}</TableCell>
                  <TableCell>
                    <Badge variant="outline">{ORIGINS[backup.origin]}</Badge>
                  </TableCell>
                  {showPlace ? (
                    <TableCell className={backup.remote ? undefined : "text-muted-foreground"}>
                      {backup.local
                        ? backup.remote
                          ? "Qui e fuori"
                          : "Solo qui"
                        : "Solo fuori"}
                    </TableCell>
                  ) : null}
                  <TableCell className="text-right tabular-nums">
                    {formatBytes(backup.sizeBytes)}
                  </TableCell>
                  <TableCell>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button
                          variant="ghost"
                          size="icon"
                          disabled={!isAdmin || busy}
                          aria-label={`Azioni per il backup di ${subject(backup)}`}
                        >
                          <EllipsisIcon />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        {backup.local ? (
                          <DropdownMenuItem asChild>
                            <a
                              href={`/api/db/backups/download?id=${encodeURIComponent(backup.id)}`}
                              download
                            >
                              <DownloadIcon />
                              Scarica
                            </a>
                          </DropdownMenuItem>
                        ) : (
                          <DropdownMenuItem
                            onSelect={() =>
                              void send(
                                "fetch",
                                { id: backup.id },
                                `Riporto sul server — ${subject(backup)}`,
                              )
                            }
                          >
                            <CloudDownloadIcon />
                            Riporta sul server
                          </DropdownMenuItem>
                        )}
                        <DropdownMenuItem
                          onSelect={() => {
                            const targets = targetsOf(backup);
                            const same = targets.find((item) => item.appId === backup.instanceId);
                            setRestore({
                              backup,
                              instanceId: (same ?? targets[0])?.appId ?? "",
                            });
                          }}
                        >
                          <RotateCcwIcon />
                          Ripristina
                        </DropdownMenuItem>
                        <DropdownMenuItem
                          variant="destructive"
                          onSelect={() => setDeleting({ backup, remote: !backup.local })}
                        >
                          <Trash2Icon />
                          Elimina
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </section>

      <Dialog open={saveTarget !== null} onOpenChange={(open) => !open && setSaveTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Salva {saveTarget?.instance.name}</DialogTitle>
            <DialogDescription>
              Il database resta in funzione durante la copia. I backup fatti a mano restano finché
              non li elimini.
            </DialogDescription>
          </DialogHeader>
          {saveTarget && saveTarget.instance.engine !== "redis" ? (
            <div className="flex flex-col gap-2">
              <Label htmlFor="backup-database">Database</Label>
              <Select
                value={saveTarget.database || ALL}
                onValueChange={(value) =>
                  setSaveTarget({ ...saveTarget, database: value === ALL ? "" : value })
                }
              >
                <SelectTrigger id="backup-database" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value={ALL}>Tutti</SelectItem>
                    {userDatabases(saveTarget.instance).map((database) => (
                      <SelectItem key={database.name} value={database.name}>
                        {database.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
          ) : (
            <p className="text-sm">Redis si salva tutto insieme.</p>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setSaveTarget(null)}>
              Annulla
            </Button>
            <Button
              onClick={() => {
                if (!saveTarget) return;
                const { instance, database } = saveTarget;
                setSaveTarget(null);
                void send(
                  "create",
                  { instanceId: instance.appId, ...(database ? { database } : {}) },
                  `Backup — ${database || instance.name}`,
                );
              }}
            >
              <SaveIcon data-icon="inline-start" />
              Salva
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={plan !== null} onOpenChange={(open) => !open && setPlan(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Backup automatico di {plan?.instance.name}</DialogTitle>
            <DialogDescription>
              Ogni giorno salva tutti i database, compresi quelli che creerai.
            </DialogDescription>
          </DialogHeader>
          {plan ? (
            <div className="flex flex-col gap-4">
              <Label className="font-normal">
                <Checkbox
                  checked={plan.enabled}
                  onCheckedChange={(value) => setPlan({ ...plan, enabled: value === true })}
                />
                Attivo
              </Label>
              <div className="grid grid-cols-2 gap-4">
                <div className="flex flex-col gap-2">
                  <Label htmlFor="backup-hour">Ora del server ({timeZone})</Label>
                  <Select
                    value={String(plan.hour)}
                    onValueChange={(value) => setPlan({ ...plan, hour: Number(value) })}
                    disabled={!plan.enabled}
                  >
                    <SelectTrigger id="backup-hour" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {Array.from({ length: 24 }, (_, hour) => (
                          <SelectItem key={hour} value={String(hour)}>
                            {formatHour(hour)}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
                <div className="flex flex-col gap-2">
                  <Label htmlFor="backup-keep">Backup da tenere</Label>
                  <Input
                    id="backup-keep"
                    type="number"
                    min={1}
                    max={365}
                    disabled={!plan.enabled}
                    value={plan.keep}
                    onChange={(event) => setPlan({ ...plan, keep: event.target.value })}
                  />
                </div>
              </div>
              <p className="text-xs text-muted-foreground">
                Per ogni database restano gli ultimi backup automatici; i più vecchi vengono
                eliminati. Quelli fatti a mano non si toccano.
              </p>
            </div>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setPlan(null)}>
              Annulla
            </Button>
            <Button
              disabled={!keepValid}
              onClick={() => {
                if (!plan) return;
                setPlan(null);
                void send("schedule", {
                  instanceId: plan.instance.appId,
                  enabled: plan.enabled,
                  hour: plan.hour,
                  keep,
                });
              }}
            >
              Salva
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={restore !== null} onOpenChange={(open) => !open && setRestore(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Ripristinare {restore ? subject(restore.backup) : ""}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {restore?.instanceId
                ? `I dati attuali verranno sostituiti con quelli del ${formatTime(restore.backup.createdAt)}. Prima Nyra ne salva una copia, che troverai in questo elenco. ${
                    restore.backup.engine === "redis"
                      ? "Redis verrà riavviato."
                      : "Durante il ripristino i siti che usano questo database possono dare errori."
                  }`
                : "Non c'è un'istanza installata in cui ripristinarlo: serve la stessa app, della stessa serie o di una più recente."}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {restore && targetsOf(restore.backup).length > 1 ? (
            <div className="flex flex-col gap-2">
              <Label htmlFor="restore-target">Ripristina in</Label>
              <Select
                value={restore.instanceId}
                onValueChange={(value) => setRestore({ ...restore, instanceId: value })}
              >
                <SelectTrigger id="restore-target" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {targetsOf(restore.backup).map((instance) => (
                      <SelectItem key={instance.appId} value={instance.appId}>
                        {instance.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!restore?.instanceId}
              onClick={() => {
                if (!restore) return;
                void send(
                  "restore",
                  { id: restore.backup.id, instanceId: restore.instanceId },
                  `Ripristino — ${subject(restore.backup)}`,
                );
                setRestore(null);
              }}
            >
              Ripristina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminare il backup?</AlertDialogTitle>
            <AlertDialogDescription>
              {deleting
                ? `${subject(deleting.backup)} di ${nameOf(deleting.backup.instanceId)}, ${formatTime(deleting.backup.createdAt)}. ${
                    deleting.backup.remote && !deleting.remote
                      ? "La copia fuori dal server resta."
                      : "Non si può annullare."
                  }`
                : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleting?.backup.local && deleting.backup.remote ? (
            <Label className="font-normal">
              <Checkbox
                checked={deleting.remote}
                onCheckedChange={(value) => setDeleting({ ...deleting, remote: value === true })}
              />
              Elimina anche la copia fuori dal server
            </Label>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (deleting) {
                  void send("delete", { id: deleting.backup.id, remote: deleting.remote });
                }
                setDeleting(null);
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
        pollPath={job?.path ?? STACK_JOBS}
        onSettled={refresh}
      />
    </div>
  );
}
